package runner

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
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
	r := New(p, s)
	r.OpenSession = func(name string) (shell.Session, error) {
		ns, err := shell.NewPipe(t.TempDir(), t.TempDir())
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { ns.Close() })
		return ns, nil
	}
	return r
}

func TestRunAll(t *testing.T) {
	r := newRunner(t, src)
	rep := r.RunAll(context.Background(), Options{})

	want := map[string]Status{
		"setup":     Passed,
		"passes":    Passed,
		"fails":     Failed,
		"expected":  Passed,
		"unchecked": Unchecked,
		"manual":    Manual,
		"slow":      Skipped,
		"cleanup":   Passed,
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

	unchecked := rep.step("unchecked")
	if out := unchecked.Blocks[0].Stdout; out != "token is [REDACTED:TOK]\n" {
		t.Errorf("redaction: %q", out)
	}
	failed := rep.step("fails")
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
	if st := rep.step("prints"); st.Status != Passed {
		t.Fatalf("status = %s: %+v", st.Status, st.Blocks[0].Checks)
	}
}

func TestBlockTiming(t *testing.T) {
	r := newRunner(t, "# x\n\n## 1. Naps\n\n```sh\nsleep 0.15\n```\n")
	before := time.Now()
	rep := r.RunAll(context.Background(), Options{})
	b := rep.step("naps").Blocks[0]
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

const withCleanup = "# P\n\n## Setup\n\n```sh\nX=1\n```\n\n## 1. One\n\n```sh\necho one\n```\n\n## Cleanup\n\n```sh\necho cleaned\n```\n"

// Checkpoint runs after every step that ran commands (so the run record's
// snapshot stays current), but not after cleanup, and also after a step
// that was interrupted.
func TestCheckpointAfterEachStep(t *testing.T) {
	r := newRunner(t, withCleanup)
	var n int
	r.Checkpoint = func(ctx context.Context) {
		if ctx.Err() != nil {
			t.Error("checkpoint given a dead context")
		}
		n++
	}
	r.RunAll(context.Background(), Options{})
	if n != 2 {
		t.Errorf("%d checkpoints, want 2 (setup and step 1, not cleanup)", n)
	}

	r = newRunner(t, "# P\n\n## 1. Hangs\n\n```sh\nsleep 10\n```\n")
	n = 0
	r.Checkpoint = func(ctx context.Context) {
		if ctx.Err() != nil {
			t.Error("checkpoint given a dead context")
		}
		n++
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	r.RunStep(ctx, r.Plan.Steps[0], Options{}, Hooks{})
	if n != 1 {
		t.Errorf("%d checkpoints after an interrupted step, want 1", n)
	}
}

// RunCleanup runs the cleanup steps that haven't run, once, even after
// the context is done.
func TestRunCleanupRunsPendingCleanupOnce(t *testing.T) {
	r := newRunner(t, withCleanup)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := r.RunCleanup(ctx, Options{})
	if len(res) != 1 || res[0].Status != Passed || res[0].Blocks[0].Stdout != "cleaned\n" {
		t.Fatalf("cleanup: %+v", res)
	}
	if again := r.RunCleanup(ctx, Options{}); len(again) != 0 {
		t.Errorf("cleanup ran twice: %+v", again)
	}
}

// If the shell has died, RunCleanup gets a working one from Revive first.
func TestRunCleanupRevivesADeadShell(t *testing.T) {
	r := newRunner(t, withCleanup)
	r.Shell.Close()
	fresh, err := shell.NewPipe(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fresh.Close() })
	revived := false
	r.Revive = func(ctx context.Context) (shell.Session, error) { revived = true; return fresh, nil }
	res := r.RunCleanup(context.Background(), Options{})
	if !revived || len(res) != 1 || res[0].Status != Passed {
		t.Fatalf("revived=%v cleanup=%+v", revived, res)
	}
}

// --include takes a step's id, or any start of its name.
func TestIncludeByNamePrefix(t *testing.T) {
	for _, id := range []string{"a-slow-one", "a-sl"} {
		r := newRunner(t, "# x\n\n## 6. A slow one\n\n```sh {excludeFromRunAll=true}\necho hi\n```\n\n```expect\nhi\n```\n")
		rep := r.RunAll(context.Background(), Options{Include: []string{id}})
		if st := rep.Steps[0].Status; st != Passed {
			t.Errorf("--include %s: slow step %s", id, st)
		}
	}
}

// expect {order=any} matches lines in any order.
func TestExpectAnyOrder(t *testing.T) {
	r := newRunner(t, "# x\n\n## 1. Workers\n\n```sh\nprintf 'b done\\na done\\n'\n```\n\n```expect {order=any}\na done\nb done\n```\n\n## 2. Workers again\n\n```sh\nprintf 'b done\\nc done\\n'\n```\n\n```expect {order=any}\na done\nb done\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	if st := rep.step("workers").Status; st != Passed {
		t.Errorf("shuffled lines: %s", st)
	}
	s2 := rep.step("workers-again")
	if s2.Status != Failed {
		t.Fatalf("wrong lines: %s", s2.Status)
	}
	var msg string
	for _, c := range s2.Blocks[0].Checks {
		if !c.Pass {
			msg = c.Message
		}
	}
	if !strings.Contains(msg, "missing") || !strings.Contains(msg, "a done") || !strings.Contains(msg, "c done") {
		t.Errorf("message:\n%s", msg)
	}
}

// UpdateExpects rewrites the expect blocks that failed with what the
// command printed (redacted), leaving passing and unchecked blocks alone.
func TestUpdateExpects(t *testing.T) {
	src := "# x\n\n## 1. Stale\n\n```sh\necho new\n```\n\n```expect\nold\n```\n\n" +
		"## 2. Fine\n\n```sh\necho same\n```\n\n```expect\nsame\n```\n\n" +
		"## 3. Unchecked\n\n```sh\necho anything\n```\n\n" +
		"## 4. Also stale\n\n```sh\nprintf 'b\\na\\n'\n```\n\n```expect {order=any}\nc\n```\n"
	path := filepath.Join(t.TempDir(), "p.md")
	os.WriteFile(path, []byte(src), 0o644)
	p, err := plan.Parse(path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	s, err := shell.NewPipe(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	r := New(p, s)
	r.RunAll(context.Background(), Options{})
	updated, err := r.UpdateExpects()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(updated, ",") != "stale,also" {
		t.Errorf("updated %v, want steps 1 and 4", updated)
	}
	got, _ := os.ReadFile(path)
	want := strings.Replace(strings.Replace(src, "```expect\nold\n```", "```expect\nnew\n```", 1), "```expect {order=any}\nc\n```", "```expect {order=any}\nb\na\n```", 1)
	if string(got) != want {
		t.Errorf("plan now:\n%s\nwant:\n%s", got, want)
	}
}
