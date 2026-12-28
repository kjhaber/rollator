package plan

import "strings"

// AcceptExpect returns src with b's expect block set to actual: replaced in
// place if b has one, otherwise inserted after b's fence. Line numbers come
// from the parse of src, so re-parse after each call.
func AcceptExpect(src []byte, b *Block, actual string) []byte {
	lines := strings.Split(string(src), "\n")
	body := strings.Split(strings.TrimRight(actual, "\n"), "\n")
	if strings.TrimSpace(actual) == "" {
		body = nil
	}
	fence := "```"
	for strings.Contains(actual, fence) {
		fence += "`"
	}
	attrs := ""
	var out []string
	if e := b.Expect; e != nil {
		if open := strings.TrimSpace(lines[e.Line-1]); strings.HasPrefix(open, "```") || strings.HasPrefix(open, "~~~") {
			if k := strings.Index(open, "expect"); k >= 0 {
				attrs = open[k+len("expect"):]
			}
		}
		out = append(out, lines[:e.Line-1]...)
		out = append(out, fence+"expect"+attrs)
		out = append(out, body...)
		out = append(out, fence)
		out = append(out, lines[e.EndLine:]...)
	} else {
		out = append(out, lines[:b.EndLine]...)
		out = append(out, "", fence+"expect")
		out = append(out, body...)
		out = append(out, fence)
		out = append(out, lines[b.EndLine:]...)
	}
	return []byte(strings.Join(out, "\n"))
}
