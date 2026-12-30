package runner

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/shell"
)

const src = "---\nrollator:\n  redact: [TOK]\n---\n# Demo\n\n" +
	"## Setup\n\n```sh\nTOK=hunter2\nX=1\n```\n\n" +
	"## 1. Passes\n\n```sh\necho \"x=$X\"\n```\n\n```expect\nx=1\n```\n\n" +
	"## 2. Fails its snapshot\n\n```sh\necho nope\n```\n\n```expect\nyes\n```\n\n" +
	"## 3. Expected failure\n\n```sh\nfalse\n```\n\n```assert\nexit 1\n```\n\n" +
	"## 4. Unchecked\n\n```sh\necho \"token is $TOK\"\n```\n\n" +
	"## 5. Manual\n\nLook at the UI.\n\n" +
	"## 6. Slow\n\n```sh {excludeFromRunAll=true}\nsleep 10\n```\n\n" +
	"## Cleanup\n\n```sh\necho bye\n```\n"

func newRunner(t *testing.T, source string) *Runner {
	t.Helper()
	p, err := plan.Parse("demo.md", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	s, err := shell.NewPipe(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return New(p, s)
}

func TestRunAll(t *testing.T) {
	r := newRunner(t, src)
	rep := r.RunAll(context.Background(), Options{})

	want := map[string]Status{
		"setup":                Passed,
		"1-passes":             Passed,
		"2-fails-its-snapshot": Failed,
		"3-expected-failure":   Passed,
		"4-unchecked":          Unchecked,
		"5-manual":             Manual,
		"6-slow":               Skipped,
		"cleanup":              Passed,
	}
	if len(rep.Steps) != len(want) {
		t.Fatalf("got %d steps", len(rep.Steps))
	}
	for _, s := range rep.Steps {
		if s.Status != want[s.ID] {
			t.Errorf("%s: status %s, want %s", s.ID, s.Status, want[s.ID])
		}
	}
	if rep.OK() {
		t.Error("report should not be OK with a failure")
	}

	unchecked := rep.step("4-unchecked")
	if out := unchecked.Blocks[0].Stdout; out != "token is [REDACTED:TOK]\n" {
		t.Errorf("redaction: %q", out)
	}
	failed := rep.step("2-fails-its-snapshot")
	if len(failed.Blocks[0].Checks) == 0 || !strings.Contains(failed.Blocks[0].Checks[1].Message, "nope") {
		t.Errorf("snapshot failure message: %+v", failed.Blocks[0].Checks)
	}

	var js map[string]any
	if err := json.Unmarshal(rep.JSON(), &js); err != nil {
		t.Fatalf("json: %v", err)
	}
	if strings.Contains(string(rep.JSON()), "hunter2") {
		t.Error("secret in JSON report")
	}
	var ju struct {
		Tests    int `xml:"tests,attr"`
		Failures int `xml:"failures,attr"`
		Skipped  int `xml:"skipped,attr"`
	}
	if err := xml.Unmarshal(rep.JUnit(), &ju); err != nil {
		t.Fatalf("junit: %v", err)
	}
	if ju.Tests != 8 || ju.Failures != 1 || ju.Skipped != 3 {
		t.Errorf("junit counts = %+v", ju)
	}
}

func TestSetupFailureSkipsStepsButRunsCleanup(t *testing.T) {
	r := newRunner(t, "# x\n\n## Setup\n\n```sh\nfalse\n```\n\n## 1. One\n\n```sh\ntrue\n```\n\n## Cleanup\n\n```sh\ntrue\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	got := []Status{rep.Steps[0].Status, rep.Steps[1].Status, rep.Steps[2].Status}
	want := []Status{Failed, Skipped, Passed}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("statuses = %v, want %v", got, want)
		}
	}
}

func TestStrictFailsUncheckedAndManual(t *testing.T) {
	r := newRunner(t, "# x\n\n## 1. Unchecked\n\n```sh\ntrue\n```\n\n## 2. Manual\n\nLook.\n")
	rep := r.RunAll(context.Background(), Options{Strict: true})
	if rep.OK() {
		t.Fatal("strict run with unchecked and manual steps should not be OK")
	}
	if r2 := newRunner(t, "# x\n\n## 1. Unchecked\n\n```sh\ntrue\n```\n"); !r2.RunAll(context.Background(), Options{}).OK() {
		t.Fatal("non-strict run with an unchecked step should be OK")
	}
}

func TestInclude(t *testing.T) {
	r := newRunner(t, "# x\n\n## 1. Slow\n\n```sh {name=slow excludeFromRunAll=true}\ntrue\n```\n")
	rep := r.RunAll(context.Background(), Options{Include: []string{"slow"}})
	if rep.Steps[0].Status != Unchecked {
		t.Fatalf("status = %s", rep.Steps[0].Status)
	}
}

// Checks see the same redacted output people do, so an expect block written
// by `u` (which never contains a secret) still matches on the next run.
func TestChecksSeeRedactedOutput(t *testing.T) {
	r := newRunner(t, "---\nrollator:\n  redact: [TOK]\n---\n# x\n\n## Setup\n\n```sh\nTOK=hunter2\n```\n\n"+
		"## 1. Prints it\n\n```sh\necho \"tok=$TOK\"\n```\n\n```expect\ntok=[REDACTED:TOK]\n```\n\n```assert\nstdout not contains \"hunter2\"\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	if st := rep.step("1-prints-it"); st.Status != Passed {
		t.Fatalf("status = %s: %+v", st.Status, st.Blocks[0].Checks)
	}
}

func TestBlockTiming(t *testing.T) {
	r := newRunner(t, "# x\n\n## 1. Naps\n\n```sh\nsleep 0.15\n```\n")
	before := time.Now()
	rep := r.RunAll(context.Background(), Options{})
	b := rep.step("1-naps").Blocks[0]
	if b.Started.Before(before) || b.Started.After(time.Now()) {
		t.Errorf("started = %v, run began %v", b.Started, before)
	}
	if b.DurationMS < 150 || b.DurationMS > 5000 {
		t.Errorf("duration = %dms, want about 150", b.DurationMS)
	}
	if !strings.Contains(string(rep.JSON()), `"started":`) {
		t.Error("JSON report has no block start time")
	}
}
