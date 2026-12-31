package runner

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

// mdSrc has a step of every status, a long stderr and guidance.
const mdSrc = "---\nrollator:\n  redact: [TOK]\n---\n# Demo\n\nWhat it shows.\n\n" +
	"## Setup\n\n```sh\nTOK=hunter2\n```\n\n" +
	"## 1. Passes\n\n```sh\necho ok\n```\n\n```expect\nok\n```\n\n" +
	"## 2. Fails its snapshot\n\n```sh\necho nope\necho \"oops $TOK\" >&2\nseq 1 60 >&2\n```\n\n```expect\nyes\n```\n\n" +
	"```if-fails\nCheck the `greeting` setting.\n```\n\n" +
	"## 3. Bad assert\n\n```sh\ntrue\n```\n\n```assert\nstdout frobnicates \"x\"\n```\n\n" +
	"## 4. Hangs\n\n```sh {timeout=300ms}\nsleep 30\n```\n\n" +
	"## 5. Unchecked\n\n```sh\necho \"token is $TOK\"\n```\n\n" +
	"## 6. Manual\n\nLook at the UI.\n\n" +
	"## 7. Slow\n\n```sh {excludeFromRunAll=true}\nsleep 10\n```\n\n" +
	"## Cleanup\n\n```sh\necho bye\n```\n"

func mdReport(t *testing.T, o Options) (string, *Report) {
	t.Helper()
	r := newRunner(t, mdSrc)
	start := time.Now()
	r.RunAll(context.Background(), o)
	for _, st := range r.Plan.Steps {
		if strings.HasSuffix(st.Title, "Manual") {
			r.SetVerdict(st.ID, false, "the banner showed hunter2 twice")
		}
	}
	rep := r.Report(o, start)
	return string(rep.Markdown()), rep
}

func TestMarkdownReport(t *testing.T) {
	md, rep := mdReport(t, Options{})
	t.Log("\n" + md)

	if strings.Contains(md, "hunter2") {
		t.Error("the demo token leaked into the Markdown report")
	}
	byTitle := map[string]*StepResult{}
	for _, s := range rep.Steps {
		_, short, ok := strings.Cut(s.Title, ". ")
		if !ok {
			short = s.Title
		}
		byTitle[short] = s
	}

	for _, want := range []string{
		"# Demo",
		"demo.md",
		"FAIL",
		// counts by status
		"3 passed", "3 failed", "1 errored", "1 unchecked", "1 skipped",
		// a failed step: id, title, line, the check, its diff, stderr
		// excerpt with how much was cut, and the guidance
		head(byTitle["Fails its snapshot"], "failed"),
		"line " + strconv.Itoa(byTitle["Fails its snapshot"].Blocks[0].Line),
		"expect (line",
		"> yes",
		"> nope",
		"oops [REDACTED:TOK]",
		"60",
		"lines cut",
		"Check the `greeting` setting.",
		// an errored step: its error
		head(byTitle["Bad assert"], "errored"),
		"frobnicates",
		// a timeout
		head(byTitle["Hangs"], "failed"),
		"timed out after 300ms",
		// reviewer notes from f, redacted
		head(byTitle["Manual"], "failed"),
		"the banner showed [REDACTED:TOK] twice",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("Markdown report lacks %q", want)
		}
	}

	// Other steps get one line each, and none of their output.
	for _, title := range []string{"Passes", "Unchecked", "Slow", "Setup", "Cleanup"} {
		s := byTitle[title]
		line := "- " + s.ID + ": " + s.Title + " (" + string(s.Status) + ")"
		if strings.Count(md, line) != 1 {
			t.Errorf("want exactly one line %q", line)
		}
		if strings.Contains(md, "### "+s.ID+":") {
			t.Errorf("%s has a detailed section, but it needs no attention", s.ID)
		}
	}
	if strings.Contains(md, "token is") {
		t.Error("an unchecked step's output is in the report")
	}
	// The middle of the long stderr is cut.
	if strings.Contains(md, "\n30\n") {
		t.Error("the long stderr was not cut to an excerpt")
	}
	if n := len(md); n > 4000 {
		t.Errorf("report is %d bytes: too long to paste into a prompt", n)
	}
}

func TestMarkdownReportStrictListsUncheckedAndManual(t *testing.T) {
	md, rep := mdReport(t, Options{Strict: true})
	for _, s := range rep.Steps {
		if strings.HasSuffix(s.Title, "Unchecked") && !strings.Contains(md, head(s, "unchecked")) {
			t.Errorf("strict: the unchecked step needs attention\n%s", md)
		}
	}
}

func TestMarkdownReportPassing(t *testing.T) {
	r := newRunner(t, "# Fine\n\n## 1. One\n\n```sh\necho hi\n```\n\n```expect\nhi\n```\n")
	md := string(r.RunAll(context.Background(), Options{}).Markdown())
	for _, want := range []string{"# Fine", "OK", "1 passed", "- one: 1. One (passed)"} {
		if !strings.Contains(md, want) {
			t.Errorf("lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "attention") {
		t.Errorf("a passing run has nothing needing attention:\n%s", md)
	}
}

func TestExcerpt(t *testing.T) {
	var lines []string
	for i := range 100 {
		lines = append(lines, "l"+strconv.Itoa(i+1))
	}
	got := mdExcerpt(strings.Join(lines, "\n")+"\n", 10)
	if !strings.Contains(got, "l1\n") || !strings.Contains(got, "l100") || strings.Contains(got, "l50\n") {
		t.Errorf("excerpt keeps the start and the end:\n%s", got)
	}
	if !strings.Contains(got, "90 lines cut") {
		t.Errorf("excerpt says how much was cut:\n%s", got)
	}
	if short := mdExcerpt("a\nb\n", 10); short != "a\nb\n" {
		t.Errorf("short text is unchanged: %q", short)
	}
	long := mdExcerpt(strings.Repeat("x", 1000)+"\n", 10)
	if len(long) > 400 || !strings.Contains(long, "chars cut") {
		t.Errorf("a long line is cut too: %d bytes", len(long))
	}
}

func TestFenceOutgrowsBackticks(t *testing.T) {
	if f := mdFence("plain"); f != "```" {
		t.Errorf("fence = %q", f)
	}
	if f := mdFence("has ```` inside"); f != "`````" {
		t.Errorf("fence = %q", f)
	}
}

// head is the heading the report gives a step that needs attention.
func head(s *StepResult, status string) string {
	return "### " + s.ID + ": " + s.Title + " (" + status + ")"
}
