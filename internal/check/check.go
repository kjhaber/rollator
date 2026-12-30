// Package check compares a command's output with what a testplan expects:
// expect snapshots and one-line assert statements.
package check

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/itchyny/gojq"
)

// Output is what a command block produced.
type Output struct {
	Stdout, Stderr string
	Exit           int
}

// Result is the outcome of one check.
type Result struct {
	Check   string `json:"check"`
	Pass    bool   `json:"pass"`
	Message string `json:"message,omitempty"`
}

// ---- Snapshots ----

// Snapshot matches output against an expect block. A line that is just
// "..." matches any number of lines; "[..]" inside a line matches any text.
// Trailing whitespace and trailing blank lines are ignored. It returns a
// diff when they don't match.
func Snapshot(want, got string) (string, bool) {
	w, g := normLines(want), normLines(got)
	pats := make([]*regexp.Regexp, len(w))
	for i, l := range w {
		if l != "..." {
			pats[i] = linePattern(l)
		}
	}
	if matchFrom(w, pats, g, 0, 0) {
		return "", true
	}
	return diff(w, pats, g), false
}

func normLines(s string) []string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i := range ls {
		ls[i] = strings.TrimRight(ls[i], " \t\r")
	}
	for len(ls) > 0 && ls[len(ls)-1] == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

func linePattern(l string) *regexp.Regexp {
	parts := strings.Split(l, "[..]")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*?") + "$")
}

func matchFrom(w []string, pats []*regexp.Regexp, g []string, i, j int) bool {
	for i < len(w) {
		if w[i] == "..." {
			for k := j; k <= len(g); k++ {
				if matchFrom(w, pats, g, i+1, k) {
					return true
				}
			}
			return false
		}
		if j >= len(g) || !pats[i].MatchString(g[j]) {
			return false
		}
		i, j = i+1, j+1
	}
	return j == len(g)
}

// diff renders expected and actual output, marking the first line where
// they part ways. It's a reading aid, not a minimal edit script.
func diff(w []string, pats []*regexp.Regexp, g []string) string {
	first := -1
	for i := 0; i < len(w) && i < len(g); i++ {
		if w[i] == "..." {
			break
		}
		if !pats[i].MatchString(g[i]) {
			first = i
			break
		}
	}
	var b strings.Builder
	b.WriteString("expected:\n")
	for i, l := range w {
		mark := "  "
		if i == first {
			mark = "> "
		}
		fmt.Fprintf(&b, "%s%s\n", mark, l)
	}
	b.WriteString("actual:\n")
	for i, l := range g {
		mark := "  "
		if i == first {
			mark = "> "
		}
		fmt.Fprintf(&b, "%s%s\n", mark, l)
	}
	return b.String()
}

// ---- Assertions ----
//
//	exit 0 | exit != 0
//	<target> [not] contains "text"
//	<target> [not] matches /regexp/      (multi-line: ^ and $ match at lines)
//	<target> [not] == "text"
//	<target> [not] jq '<expr>'           (target must be one JSON value; expr must yield true)
//
// <target> is stdout, stderr, or `line N` of stdout (1-based; negative counts from the end).
// Strings take "double" (JSON escapes) or 'single' (raw) quotes.

// Assertion is one parsed assert line.
type Assertion struct {
	src    string
	target string // "exit", "stdout", "stderr", "line"
	line   int
	negate bool
	op     string // "==", "!=", "contains", "matches", "jq"
	arg    string
	re     *regexp.Regexp
	jq     *gojq.Code
	exit   int
}

// ParseAssertion parses one assert line.
func ParseAssertion(s string) (*Assertion, error) {
	toks, err := tokenize(s)
	if err != nil {
		return nil, fmt.Errorf("assert %q: %w", s, err)
	}
	a := &Assertion{src: s}
	fail := func(msg string) (*Assertion, error) { return nil, fmt.Errorf("assert %q: %s", s, msg) }
	if len(toks) == 0 {
		return fail("empty")
	}
	switch toks[0].text {
	case "exit":
		a.target = "exit"
		rest := toks[1:]
		a.op = "=="
		if len(rest) == 2 && rest[0].text == "!=" {
			a.op, rest = "!=", rest[1:]
		}
		if len(rest) != 1 {
			return fail("want `exit N` or `exit != N`")
		}
		n, err := strconv.Atoi(rest[0].text)
		if err != nil {
			return fail("exit code must be a number")
		}
		a.exit = n
		return a, nil
	case "stdout", "stderr":
		a.target, toks = toks[0].text, toks[1:]
	case "line":
		if len(toks) < 2 {
			return fail("want `line N ...`")
		}
		n, err := strconv.Atoi(toks[1].text)
		if err != nil || n == 0 {
			return fail("line number must be a non-zero integer")
		}
		a.target, a.line, toks = "line", n, toks[2:]
	default:
		return fail("want exit, stdout, stderr or line N")
	}
	if len(toks) > 0 && toks[0].text == "not" && !toks[0].quoted {
		a.negate, toks = true, toks[1:]
	}
	if len(toks) != 2 || !toks[1].quoted && toks[0].text != "jq" {
		return fail("want `<target> [not] contains|matches|==|jq <value>`")
	}
	a.op, a.arg = toks[0].text, toks[1].text
	switch a.op {
	case "contains", "==":
	case "matches":
		if toks[1].kind != '/' {
			return fail("matches takes a /regexp/")
		}
		re, err := regexp.Compile("(?m)" + a.arg)
		if err != nil {
			return fail(err.Error())
		}
		a.re = re
	case "jq":
		q, err := gojq.Parse(a.arg)
		if err != nil {
			return fail("jq: " + err.Error())
		}
		code, err := gojq.Compile(q)
		if err != nil {
			return fail("jq: " + err.Error())
		}
		a.jq = code
	default:
		return fail("unknown operator " + a.op)
	}
	return a, nil
}

func (a *Assertion) String() string { return a.src }

// Check runs the assertion against output.
func (a *Assertion) Check(o Output) Result {
	r := Result{Check: a.src}
	if a.target == "exit" {
		r.Pass = (o.Exit == a.exit) == (a.op == "==")
		if !r.Pass {
			r.Message = fmt.Sprintf("exit code was %d", o.Exit)
		}
		return r
	}
	subject := o.Stdout
	switch a.target {
	case "stderr":
		subject = o.Stderr
	case "line":
		ls := normLines(o.Stdout)
		k := a.line - 1
		if a.line < 0 {
			k = len(ls) + a.line
		}
		if k < 0 || k >= len(ls) {
			r.Message = fmt.Sprintf("stdout has %d lines", len(ls))
			return r
		}
		subject = ls[k]
	}

	var ok bool
	var why string
	switch a.op {
	case "contains":
		ok = strings.Contains(subject, a.arg)
	case "==":
		ok = strings.TrimRight(subject, "\n") == a.arg
	case "matches":
		ok = a.re.MatchString(subject)
	case "jq":
		ok, why = a.runJQ(subject)
	}
	if a.negate {
		ok = !ok
	}
	r.Pass = ok
	if !ok {
		if why == "" {
			why = fmt.Sprintf("%s was %s", a.targetName(), excerpt(subject))
		}
		r.Message = why
	}
	return r
}

func (a *Assertion) targetName() string {
	if a.target == "line" {
		return fmt.Sprintf("line %d", a.line)
	}
	return a.target
}

func (a *Assertion) runJQ(subject string) (bool, string) {
	dec := json.NewDecoder(strings.NewReader(subject))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return false, fmt.Sprintf("%s is not JSON: %v", a.targetName(), err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return false, fmt.Sprintf("%s is not a single JSON value (use `line N jq ...`)", a.targetName())
	}
	v = normalizeNumbers(v)
	iter := a.jq.Run(v)
	got, ok := iter.Next()
	if !ok {
		return false, "jq produced no output"
	}
	if err, isErr := got.(error); isErr {
		return false, "jq: " + err.Error()
	}
	if got != true {
		b, _ := json.Marshal(got)
		return false, fmt.Sprintf("jq gave %s for %s", b, excerpt(subject))
	}
	return true, ""
}

// gojq wants float64/int, not json.Number.
func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return int(i)
		}
		f, _ := t.Float64()
		return f
	case []any:
		for i := range t {
			t[i] = normalizeNumbers(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = normalizeNumbers(t[k])
		}
	}
	return v
}

func excerpt(s string) string {
	s = strings.TrimRight(s, "\n")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return strconv.Quote(s)
}

type token struct {
	text   string
	quoted bool
	kind   byte // 0, '"', '\'', '/'
}

func tokenize(s string) ([]token, error) {
	var toks []token
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return nil, errors.New("unterminated string")
			}
			var v string
			if err := json.Unmarshal([]byte(s[i:j+1]), &v); err != nil {
				return nil, fmt.Errorf("bad string: %w", err)
			}
			toks = append(toks, token{v, true, '"'})
			i = j + 1
		case c == '\'' || c == '/':
			// Raw: runs to the last matching quote on the line, so jq
			// expressions and regexps can contain the delimiter.
			j := strings.LastIndexByte(s, c)
			if j <= i {
				return nil, fmt.Errorf("unterminated %c", c)
			}
			toks = append(toks, token{s[i+1 : j], true, c})
			i = j + 1
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' {
				j++
			}
			toks = append(toks, token{text: s[i:j]})
			i = j
		}
	}
	return toks, nil
}

// SnapshotAnyOrder is Snapshot for expect {order=any}: output whose lines
// come in no fixed order (parallel workers, map iteration). Each expected
// line, [..] wildcards and all, must match a different output line. Output
// lines left over fail it, unless the block has a "..." line. On failure
// it lists the expected lines nothing matched and the output lines left.
func SnapshotAnyOrder(want, got string) (string, bool) {
	w, g := normLines(want), normLines(got)
	extraOK := false
	var pats []*regexp.Regexp
	var lines []string
	for _, l := range w {
		if l == "..." {
			extraOK = true
			continue
		}
		pats, lines = append(pats, linePattern(l)), append(lines, l)
	}
	if len(g) == 1 && g[0] == "" {
		g = nil
	}
	// Maximum bipartite matching (Kuhn's algorithm): expected line i takes
	// output line owner⁻¹; small inputs, so the simple version will do.
	owner := make([]int, len(g)) // output line -> expected line, or -1
	for j := range owner {
		owner[j] = -1
	}
	var try func(i int, seen []bool) bool
	try = func(i int, seen []bool) bool {
		for j := range g {
			if seen[j] || !pats[i].MatchString(g[j]) {
				continue
			}
			seen[j] = true
			if owner[j] < 0 || try(owner[j], seen) {
				owner[j] = i
				return true
			}
		}
		return false
	}
	matched := make([]bool, len(pats))
	for i := range pats {
		matched[i] = try(i, make([]bool, len(g)))
	}
	var missing, unexpected []string
	for i, ok := range matched {
		if !ok {
			missing = append(missing, lines[i])
		}
	}
	if !extraOK {
		for j, o := range owner {
			if o < 0 {
				unexpected = append(unexpected, g[j])
			}
		}
	}
	if len(missing) == 0 && len(unexpected) == 0 {
		return "", true
	}
	var b strings.Builder
	b.WriteString("output doesn't match (lines in any order)\n")
	if len(missing) > 0 {
		b.WriteString("missing: expected lines no output line matched\n")
		for _, l := range missing {
			b.WriteString("  - " + l + "\n")
		}
	}
	if len(unexpected) > 0 {
		b.WriteString("unexpected: output lines no expected line matched\n")
		for _, l := range unexpected {
			b.WriteString("  + " + l + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), false
}
