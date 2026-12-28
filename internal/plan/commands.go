package plan

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Commands splits a block's code into its top-level commands, so a person
// can run or copy one at a time. Each command covers whole lines: a
// command's continuation lines and heredoc bodies belong to it, commands
// that share a line merge, and comment-only lines belong to none. Code that
// doesn't parse as bash is one command.
func Commands(code string) []Command {
	lines := strings.Split(strings.TrimRight(code, "\n"), "\n")
	if strings.TrimSpace(code) == "" {
		return nil
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(code), "")
	if err != nil {
		return []Command{{Text: strings.Join(lines, "\n"), StartLine: 1, EndLine: len(lines)}}
	}

	type span struct{ start, end int }
	var spans []span
	for _, st := range f.Stmts {
		s := span{int(st.Pos().Line()), int(st.End().Line())}
		// Heredoc bodies end after the statement's own End.
		syntax.Walk(st, func(n syntax.Node) bool {
			if n != nil && n.End().IsValid() && int(n.End().Line()) > s.end {
				s.end = int(n.End().Line())
			}
			return true
		})
		if r := strings.TrimSpace(lines[min(s.end, len(lines))-1]); r == "" && s.end > s.start {
			s.end-- // an End just past a trailing newline
		}
		if n := len(spans); n > 0 && s.start <= spans[n-1].end {
			spans[n-1].end = max(spans[n-1].end, s.end)
			continue
		}
		spans = append(spans, s)
	}
	out := make([]Command, 0, len(spans))
	for _, s := range spans {
		end := min(s.end, len(lines))
		out = append(out, Command{Text: strings.Join(lines[s.start-1:end], "\n"), StartLine: s.start, EndLine: end})
	}
	return out
}
