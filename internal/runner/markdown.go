package runner

import (
	"fmt"
	"strings"
)

// How much of a block the Markdown report keeps, in lines. Longer text is
// cut in the middle, keeping its start and its end, and says how much went.
const (
	mdCodeLines   = 10
	mdOutputLines = 12
	mdCheckLines  = 24
	mdLineChars   = 200
)

// Markdown renders the report short enough to paste into a coding agent's
// prompt: the counts, then for each step that needs attention only what it
// takes to act on it, then one line for each other step. Like the other
// reports it holds only redacted text.
func (r *Report) Markdown() []byte {
	ok := r.OK()
	var b strings.Builder
	title := r.Title
	if title == "" {
		title = r.Plan
	}
	verdict := "OK"
	if !ok {
		verdict = "FAIL"
	}
	strict := ""
	if r.Strict {
		strict = " · strict"
	}
	fmt.Fprintf(&b, "# %s\n\n`%s` · **%s** · %s · %.1fs%s\n", title, r.Plan, verdict, r.counts(), float64(r.DurationMS)/1000, strict)

	var attention, others []*StepResult
	for _, s := range r.Steps {
		if r.needsAttention(s) {
			attention = append(attention, s)
		} else {
			others = append(others, s)
		}
	}
	if len(attention) > 0 {
		b.WriteString("\n## Needs attention\n")
		for _, s := range attention {
			r.mdStep(&b, s)
		}
	}
	if len(others) > 0 {
		b.WriteString("\n## Other steps\n\n")
		for _, s := range others {
			fmt.Fprintf(&b, "- %s: %s (%s)", s.ID, s.Title, s.Status)
			if s.Status == Skipped && s.Error != "" {
				fmt.Fprintf(&b, ": %s", s.Error)
			}
			if s.Notes != "" {
				fmt.Fprintf(&b, ". Reviewer: %s", oneLine(s.Notes))
			}
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}

// counts is the summary in a fixed order, leaving out statuses no step has.
func (r *Report) counts() string {
	var parts []string
	for _, s := range []Status{Passed, Failed, Errored, Unchecked, Manual, Skipped, Pending, Running} {
		if n := r.Summary[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, s))
		}
	}
	return strings.Join(parts, ", ")
}

// needsAttention is whether a step counts against the run, the same rule
// as OK.
func (r *Report) needsAttention(s *StepResult) bool {
	switch s.Status {
	case Failed, Errored, Pending, Running:
		return true
	case Unchecked, Manual:
		return r.Strict
	}
	return false
}

func (r *Report) mdStep(b *strings.Builder, s *StepResult) {
	fmt.Fprintf(b, "\n### %s: %s (%s)\n\n", s.ID, s.Title, s.Status)
	fmt.Fprintf(b, "Step at `%s:%d`.\n", r.Plan, s.Line)
	switch {
	case s.Verdict == "fail":
		fmt.Fprintf(b, "\nFailed by the reviewer: %s\n", orNone(s.Notes))
	case s.Notes != "":
		fmt.Fprintf(b, "\nReviewer's notes: %s\n", s.Notes)
	}
	if s.Error != "" {
		fmt.Fprintf(b, "\nError: %s\n", s.Error)
	}
	switch s.Status {
	case Unchecked:
		b.WriteString("\nIt ran, but the demo states no checks: it needs a person's verdict, or an expect or assert block.\n")
	case Manual:
		b.WriteString("\nIt has no commands: it needs a person's verdict.\n")
	case Pending, Running:
		b.WriteString("\nThe run stopped before this step finished.\n")
	}
	for _, bl := range s.Blocks {
		if failed(bl) {
			mdBlock(b, bl)
		}
	}
}

func mdBlock(b *strings.Builder, bl *BlockResult) {
	fmt.Fprintf(b, "\n#### Block at line %d, exit %d", bl.Line, bl.Exit)
	if bl.Session != "" {
		fmt.Fprintf(b, ", session %s", bl.Session)
	}
	b.WriteString("\n\n")
	mdFenced(b, "sh", mdExcerpt(bl.Code, mdCodeLines))
	if bl.Error != "" {
		fmt.Fprintf(b, "\nError: %s\n", bl.Error)
	}
	diffShown := false
	for _, c := range bl.Checks {
		if c.Pass {
			continue
		}
		msg := strings.TrimRight(c.Message, "\n")
		if !strings.Contains(msg, "\n") {
			fmt.Fprintf(b, "\nFailed check `%s`: %s\n", c.Check, orNone(msg))
			continue
		}
		fmt.Fprintf(b, "\nFailed check `%s`:\n\n", c.Check)
		mdFenced(b, "", mdExcerpt(msg, mdCheckLines))
		diffShown = diffShown || strings.HasPrefix(c.Check, "expect")
	}
	if len(bl.Stuck) > 0 {
		var pids []string
		for _, p := range bl.Stuck {
			pids = append(pids, fmt.Sprint(p.PID))
		}
		fmt.Fprintf(b, "\nStill running: process %s.\n", strings.Join(pids, ", "))
	}
	// An expect block's diff already shows what the command printed.
	if bl.Stdout != "" && !diffShown {
		b.WriteString("\nstdout:\n\n")
		mdFenced(b, "", mdExcerpt(bl.Stdout, mdOutputLines))
	}
	if bl.Stderr != "" {
		b.WriteString("\nstderr:\n\n")
		mdFenced(b, "", mdExcerpt(bl.Stderr, mdOutputLines))
	}
	if g := strings.TrimSpace(bl.Guidance); g != "" {
		b.WriteString("\nIf it fails, the demo says:\n\n")
		for _, l := range strings.Split(g, "\n") {
			b.WriteString(strings.TrimRight("> "+l, " ") + "\n")
		}
	}
}

// mdExcerpt keeps the first and last lines of s, n in all, and cuts long
// lines, saying how much it cut each time.
func mdExcerpt(s string, n int) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		if r := []rune(l); len(r) > mdLineChars {
			lines[i] = fmt.Sprintf("%s… (%d chars cut)", string(r[:mdLineChars]), len(r)-mdLineChars)
		}
	}
	if len(lines) > n {
		head := n / 2
		tail := n - head
		cut := fmt.Sprintf("… (%d lines cut)", len(lines)-n)
		lines = append(append(lines[:head:head], cut), lines[len(lines)-tail:]...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// mdFence is a code fence longer than any run of backticks in s, so s
// can't close it early.
func mdFence(s string) string {
	longest, run := 0, 0
	for _, c := range s {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

func mdFenced(b *strings.Builder, lang, text string) {
	f := mdFence(text)
	fmt.Fprintf(b, "%s%s\n%s%s\n", f, lang, text, f)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func orNone(s string) string {
	if s == "" {
		return "(no message)"
	}
	return s
}
