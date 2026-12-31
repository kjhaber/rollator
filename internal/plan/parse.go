package plan

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Languages whose fences rollator runs. All of them run in bash: the demos
// rollator targets use bash features ($SECONDS, functions, [[ ]]).
var shellLangs = map[string]bool{"sh": true, "bash": true, "shell": true}

// Parse reads a demo. It scans lines rather than building a full
// Markdown AST: the format needs only ATX headings and fences, and keeping
// line numbers exact lets rollator point at (and later rewrite) blocks.
func Parse(path string, src []byte) (*Plan, error) {
	p := &Plan{Path: path}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	i := 0

	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		end := -1
		for j := 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "---" {
				end = j
				break
			}
		}
		if end < 0 {
			return nil, fmt.Errorf("%s:1: frontmatter is not closed", path)
		}
		var fm struct {
			Rollator Meta `yaml:"rollator"`
		}
		if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &fm); err != nil {
			return nil, fmt.Errorf("%s: frontmatter: %w", path, err)
		}
		p.Meta = fm.Rollator
		if len(p.Meta.Pages) > 0 && !p.Meta.Browser {
			return nil, fmt.Errorf("%s: frontmatter: pages: names page files for browser actions, so it needs browser: true", path)
		}
		if t := p.Meta.Timeout; t != "" {
			if d, err := time.ParseDuration(t); err != nil || d <= 0 {
				return nil, fmt.Errorf("%s: frontmatter: timeout %q: want a duration such as 30s or 2m (never unlimited)", path, t)
			}
		}
		i = end + 1
	}

	var (
		cur       *Step
		desc      strings.Builder
		intro     strings.Builder
		lastBlock *Block
	)
	flush := func() {
		if cur != nil {
			cur.Description = strings.TrimSpace(desc.String())
			p.Steps = append(p.Steps, cur)
		}
		desc.Reset()
		lastBlock = nil
	}
	write := func(s string) {
		if cur == nil {
			if p.Title != "" {
				intro.WriteString(s + "\n")
			}
			return
		}
		desc.WriteString(s + "\n")
	}

	for ; i < len(lines); i++ {
		line := lines[i]
		lineNo := i + 1

		if fence, info, ok := openFence(line); ok {
			// Find the closing fence.
			var body []string
			j := i + 1
			for ; j < len(lines); j++ {
				if closesFence(lines[j], fence) {
					break
				}
				body = append(body, lines[j])
			}
			code := ""
			if len(body) > 0 {
				code = strings.Join(body, "\n") + "\n"
			}
			lang, rest := splitInfo(info)
			when := ""
			if lang == "if-fails" && !strings.HasPrefix(strings.TrimSpace(rest), "{") {
				if when, rest = strings.TrimSpace(rest), ""; when != "" && when != "timeout" {
					return nil, fmt.Errorf("%s:%d: if-fails %s: want ```if-fails, or ```if-fails timeout for timeouts only", path, lineNo, when)
				}
			}
			attrs, err := parseAttrs(rest)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			raw := strings.Join(lines[i:min(j+1, len(lines))], "\n")
			i = j

			switch {
			case cur != nil && shellLangs[lang]:
				lastBlock = &Block{Lang: lang, Attrs: attrs, Code: code, Line: lineNo, EndLine: j + 1}
				if err := stopAttrs(lastBlock); err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				if err := highlightAttr(lastBlock); err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				cur.Blocks = append(cur.Blocks, lastBlock)
				if len(cur.Blocks) == 1 && attrs["name"] != "" {
					cur.Name = attrs["name"]
				}
				if attrs["excludeFromRunAll"] == "true" {
					cur.ExcludeFromRunAll = true
				}
			case lang == "mermaid":
				d := Diagram{Source: code, Line: lineNo}
				if cur == nil {
					p.Diagrams = append(p.Diagrams, d)
				} else {
					cur.Diagrams = append(cur.Diagrams, d)
				}
			case lang == "if-fails":
				if lastBlock == nil {
					return nil, fmt.Errorf("%s:%d: if-fails block has no command block before it", path, lineNo)
				}
				lastBlock.IfFails = append(lastBlock.IfFails, Guidance{When: when, Text: strings.TrimSpace(code), Line: lineNo})
			case lang == "expect" || lang == "assert":
				if lastBlock == nil {
					return nil, fmt.Errorf("%s:%d: %s block has no command block before it", path, lineNo, lang)
				}
				if lastBlock.Background {
					return nil, fmt.Errorf("%s:%d: %s block follows a background command, which is still running and can't be checked", path, lineNo, lang)
				}
				if lang == "expect" {
					if lastBlock.Expect != nil {
						return nil, fmt.Errorf("%s:%d: second expect block for one command", path, lineNo)
					}
					lastBlock.Expect = &Expect{Text: code, Attrs: attrs, Line: lineNo, EndLine: j + 1}
				} else {
					for _, a := range body {
						if a = strings.TrimSpace(a); a != "" && !strings.HasPrefix(a, "#") {
							lastBlock.Asserts = append(lastBlock.Asserts, a)
						}
					}
				}
			default:
				write(raw)
			}
			continue
		}

		if level, title, ok := heading(line); ok && level <= 2 {
			if level == 1 && p.Title == "" && cur == nil {
				p.Title = title
				continue
			}
			if level == 2 {
				flush()
				cur = &Step{Title: title, Line: lineNo, Name: slug(numbered.ReplaceAllString(title, ""))}
				switch strings.ToLower(title) {
				case "setup":
					cur.Kind = KindSetup
				case "cleanup", "teardown":
					cur.Kind = KindCleanup
				}
				continue
			}
		}
		write(line)
	}
	flush()
	p.Intro = strings.TrimSpace(intro.String())
	if err := checkHighlights(p); err != nil {
		return nil, err
	}

	assignIDs(p.Steps)
	return p, nil
}

var fenceRe = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")

func openFence(line string) (fence, info string, ok bool) {
	m := fenceRe.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	if m[1][0] == '`' && strings.Contains(m[2], "`") {
		return "", "", false
	}
	return m[1], strings.TrimSpace(m[2]), true
}

func closesFence(line, fence string) bool {
	t := strings.TrimSpace(line)
	return len(t) >= len(fence) && strings.Trim(t, string(fence[0])) == "" && t[0] == fence[0]
}

func splitInfo(info string) (lang, rest string) {
	if k := strings.IndexAny(info, " \t{"); k >= 0 {
		return info[:k], strings.TrimSpace(info[k:])
	}
	return info, ""
}

var headingRe = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)

func heading(line string) (int, string, bool) {
	m := headingRe.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false
	}
	return len(m[1]), m[2], true
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

var attrRe = regexp.MustCompile(`([A-Za-z_][\w.-]*)\s*=\s*("(?:[^"\\]|\\.)*"|[^\s}]+)`)

// parseAttrs reads Runme-style fence attributes: {name=x key=value} or a
// JSON object.
func parseAttrs(s string) (map[string]string, error) {
	out := map[string]string{}
	s = strings.TrimSpace(s)
	if s == "" {
		return out, nil
	}
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, fmt.Errorf("fence attributes must be in braces: %q", s)
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if strings.HasPrefix(inner, `"`) {
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			return nil, fmt.Errorf("fence attributes: %w", err)
		}
		for k, v := range m {
			out[k] = fmt.Sprint(v)
		}
		return out, nil
	}
	rest := inner
	for _, m := range attrRe.FindAllStringSubmatchIndex(inner, -1) {
		v := inner[m[4]:m[5]]
		if strings.HasPrefix(v, `"`) {
			if uq, err := unquote(v); err == nil {
				v = uq
			}
		}
		out[inner[m[2]:m[3]]] = v
		rest = strings.Replace(rest, inner[m[0]:m[1]], " ", 1)
	}
	if strings.TrimSpace(rest) != "" {
		return nil, fmt.Errorf("fence attributes: leftover %q", strings.TrimSpace(rest))
	}
	return out, nil
}

func unquote(s string) (string, error) {
	var v string
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}

var numbered = regexp.MustCompile(`^\d+[.)]\s+`)

// assignIDs gives each step the shortest whole-word prefix of its name
// that no other step's name starts with. Heading numbers play no part, so
// adding a step renames only steps whose names it shares a prefix with. A
// repeated name (a copy-paste, say) gets "-2", "-3": the first keeps it.
func assignIDs(steps []*Step) {
	taken := map[string]int{}
	for _, s := range steps {
		if s.Name == "" {
			s.Name = "step"
		}
		words := strings.Split(s.Name, "-")
		s.ID = s.Name
		for n := 1; n <= len(words); n++ {
			p := strings.Join(words[:n], "-")
			clash := false
			for _, o := range steps {
				if o != s && o.Name != s.Name && strings.HasPrefix(o.Name, p) {
					clash = true
					break
				}
			}
			if !clash {
				s.ID = p
				break
			}
		}
		if k := taken[s.Name]; k > 0 {
			s.ID = fmt.Sprintf("%s-%d", s.ID, k+1)
		}
		taken[s.Name]++
	}
	// A "-2" can collide with a real name; keep ids unique regardless.
	seen := map[string]bool{}
	for _, s := range steps {
		for base, k := s.ID, 2; seen[s.ID]; k++ {
			s.ID = fmt.Sprintf("%s-%d", base, k)
		}
		seen[s.ID] = true
	}
}

// Find resolves a reference to a step, as --include gives one: a step's
// id, else its whole name, else the start of its name. The first step
// that matches wins.
func (p *Plan) Find(ref string) *Step {
	if ref == "" {
		return nil
	}
	for _, match := range []func(*Step) bool{
		func(s *Step) bool { return s.ID == ref },
		func(s *Step) bool { return s.Name == ref },
		func(s *Step) bool { return strings.HasPrefix(s.Name, ref) },
	} {
		for _, s := range p.Steps {
			if match(s) {
				return s
			}
		}
	}
	return nil
}

var nodeNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// highlightAttr reads {highlight=a,b}: node names, separated by commas.
func highlightAttr(b *Block) error {
	v, ok := b.Attrs["highlight"]
	if !ok {
		return nil
	}
	for n := range strings.SplitSeq(v, ",") {
		n = strings.TrimSpace(n)
		if !nodeNameRe.MatchString(n) {
			return fmt.Errorf("highlight=%q: want node names separated by commas, such as highlight=server,store", v)
		}
		b.Highlight = append(b.Highlight, n)
	}
	return nil
}

// checkHighlights makes sure each highlight names a node of the diagram
// its step shows. Mermaid isn't parsed here: a name must appear in the
// diagram's source as a whole word, which catches typos and renames.
func checkHighlights(p *Plan) error {
	for _, s := range p.Steps {
		shown := s.ShownDiagrams(p)
		for _, b := range s.Blocks {
			for _, n := range b.Highlight {
				if len(shown) == 0 {
					return fmt.Errorf("%s:%d: highlight=%s: the demo has no mermaid diagram to highlight", p.Path, b.Line, n)
				}
				word := regexp.MustCompile(`(^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(n) + `($|[^A-Za-z0-9_-])`)
				if !slices.ContainsFunc(shown, func(d Diagram) bool { return word.MatchString(d.Source) }) {
					return fmt.Errorf("%s:%d: highlight=%s: the diagram at line %d has no node %q", p.Path, b.Line, n, shown[0].Line, n)
				}
			}
		}
	}
	return nil
}

var signals = []string{"INT", "TERM", "KILL", "HUP", "QUIT"}

var sessionNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// stopAttrs reads a block's timeout, signal, interrupt, session and
// background attributes.
func stopAttrs(b *Block) error {
	if v, ok := b.Attrs["session"]; ok {
		if v != "default" {
			if !sessionNameRe.MatchString(v) {
				return fmt.Errorf("session=%q: want a name like server (a letter, then letters, digits, _ or -)", v)
			}
			b.Session = v
		}
	}
	if v, ok := b.Attrs["background"]; ok {
		if v != "true" && v != "false" {
			return fmt.Errorf("background=%q: want true or false", v)
		}
		b.Background = v == "true"
	}
	if b.Background {
		for _, name := range []string{"timeout", "interrupt", "signal"} {
			if _, ok := b.Attrs[name]; ok {
				return fmt.Errorf("background=true: %s doesn't apply, because the step doesn't wait for the command", name)
			}
		}
	}
	for _, a := range []struct {
		name string
		to   *time.Duration
	}{{"timeout", &b.Timeout}, {"interrupt", &b.Interrupt}} {
		v, ok := b.Attrs[a.name]
		if !ok {
			continue
		}
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return fmt.Errorf("%s=%q: want a duration such as 30s or 2m", a.name, v)
		}
		*a.to = d
	}
	if v, ok := b.Attrs["signal"]; ok {
		s := strings.TrimPrefix(strings.ToUpper(v), "SIG")
		if !slices.Contains(signals, s) {
			return fmt.Errorf("signal=%q: want one of %s", v, strings.Join(signals, ", "))
		}
		b.Signal = s
	}
	return nil
}
