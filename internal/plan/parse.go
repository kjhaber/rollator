package plan

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Languages whose fences rollator runs. All of them run in bash: the plans
// rollator targets use bash features ($SECONDS, functions, [[ ]]).
var shellLangs = map[string]bool{"sh": true, "bash": true, "shell": true}

// Parse reads a testplan. It scans lines rather than building a full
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
			attrs, err := parseAttrs(rest)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			raw := strings.Join(lines[i:min(j+1, len(lines))], "\n")
			i = j

			switch {
			case cur != nil && shellLangs[lang]:
				lastBlock = &Block{Lang: lang, Attrs: attrs, Code: code, Line: lineNo, EndLine: j + 1}
				cur.Blocks = append(cur.Blocks, lastBlock)
				if len(cur.Blocks) == 1 && attrs["name"] != "" {
					cur.ID = attrs["name"]
				}
				if attrs["excludeFromRunAll"] == "true" {
					cur.ExcludeFromRunAll = true
				}
			case lang == "expect" || lang == "assert":
				if lastBlock == nil {
					return nil, fmt.Errorf("%s:%d: %s block has no command block before it", path, lineNo, lang)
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
				cur = &Step{Title: title, Line: lineNo, ID: shortID(title), LongID: slug(title)}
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

	seen := map[string]bool{}
	for _, s := range p.Steps {
		if seen[s.ID] {
			return nil, fmt.Errorf("%s:%d: duplicate step id %q", path, s.Line, s.ID)
		}
		seen[s.ID] = true
	}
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
	for _, m := range attrRe.FindAllStringSubmatch(inner, -1) {
		v := m[2]
		if strings.HasPrefix(v, `"`) {
			if uq, err := unquote(v); err == nil {
				v = uq
			}
		}
		out[m[1]] = v
	}
	return out, nil
}

func unquote(s string) (string, error) {
	var v string
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}

var numbered = regexp.MustCompile(`^(\d+)[.)]\s`)

// shortID is a step's id from its heading: the number of a numbered
// heading ("8. The owner approves..." is "8"), else a slug of its first
// four words.
func shortID(title string) string {
	if m := numbered.FindStringSubmatch(title); m != nil {
		return m[1]
	}
	s := strings.Split(slug(title), "-")
	if len(s) > 4 {
		s = s[:4]
	}
	return strings.Join(s, "-")
}
