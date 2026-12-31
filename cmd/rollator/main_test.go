package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
)

// The example plan must stay green: it is the format's showcase.
func TestExamplePlan(t *testing.T) {
	for _, tool := range []string{"jq", "curl", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("needs %s", tool)
		}
	}
	report := filepath.Join(t.TempDir(), "report.json")
	mdReport := filepath.Join(t.TempDir(), "report.md")
	var out, errOut bytes.Buffer
	code := run([]string{"run", "-C", "../..", "--report-json", report, "--report-md", mdReport, "../../examples/kv-demo.md"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
	}

	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Summary map[string]int `json:"summary"`
		Steps   []struct {
			ID, Status string
		} `json:"steps"`
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	// One of each kind of step the format has.
	for status, n := range map[string]int{"unchecked": 1, "manual": 1, "skipped": 1} {
		if rep.Summary[status] != n {
			t.Errorf("%s steps = %d, want %d (summary %v)", status, rep.Summary[status], n, rep.Summary)
		}
	}
	if strings.Contains(string(b), "s3cr3t-demo-token") {
		t.Error("the demo token leaked into the report")
	}
	md, err := os.ReadFile(mdReport)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "# Demo: kv, a toy key-value store") || !strings.Contains(string(md), "OK") {
		t.Errorf("Markdown report:\n%s", md)
	}
	if strings.Contains(string(md), "s3cr3t-demo-token") {
		t.Error("the demo token leaked into the Markdown report")
	}

	// --strict holds unchecked and manual steps against the run.
	if code := run([]string{"run", "-C", "../..", "--strict", "../../examples/kv-demo.md"}, &out, &errOut); code != 1 {
		t.Errorf("strict exit = %d, want 1", code)
	}
}

// Homebrew's formula test runs `rollator --version`; it must succeed
// without a plan file.
func TestVersionFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"--version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	got := strings.TrimSpace(out.String())
	if !strings.HasPrefix(got, "rollator ") || strings.TrimPrefix(got, "rollator ") == "" {
		t.Fatalf("stdout %q, want rollator <version>", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr %q, want empty", errOut.String())
	}
}

func TestSessionOutcome(t *testing.T) {
	ok := sessionOutcome(&runner.Report{Summary: runner.Summary{runner.Passed: 2, runner.Unchecked: 1}})
	if ok != "OK · 2 passed, 1 unchecked" {
		t.Fatalf("outcome = %q", ok)
	}
	bad := sessionOutcome(&runner.Report{Summary: runner.Summary{runner.Passed: 1, runner.Failed: 1, runner.Pending: 3}})
	if bad != "FAIL · 1 passed, 1 failed" {
		t.Fatalf("outcome = %q", bad)
	}
	if got := sessionOutcome(&runner.Report{Summary: runner.Summary{runner.Pending: 4}}); got != "" {
		t.Fatalf("nothing ran = %q", got)
	}
	if got := sessionOutcome(nil); got != "" {
		t.Fatalf("nil = %q", got)
	}
}

func TestDirectoryCommands(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.md", "# Beta\n\n## 1. One\n\n```sh\ntrue\n```\n")
	write("a.md", "# Alpha\n\n## Setup\n\n```sh\ntrue\n```\n\n## 1. Two\n\n```sh\ntrue\n```\n")
	write("broken.md", "# Broken\n\n## 1. Nope\n\n```assert\nexit 0\n```\n")
	write("boom.md", "# Boom\n\n## 1. Side effect\n\n```sh\ntouch "+marker+"\n```\n")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("nested/inner.md", "# Nested\n\n## 1. Skip\n\n```sh\ntrue\n```\n")

	t.Run("list", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run([]string{"list", dir}, &out, &errOut); code != 0 {
			t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
		}
		for _, text := range []string{"a.md", "Alpha", "2 steps", "b.md", "Beta", "1 step", "broken.md", "assert block has no command block before it"} {
			if !strings.Contains(out.String(), text) {
				t.Errorf("list missing %q:\n%s", text, out.String())
			}
		}
		if strings.Contains(out.String(), "Nested") || strings.Contains(out.String(), "inner.md") {
			t.Errorf("list recursed:\n%s", out.String())
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("list ran a demo")
		}
	})

	reject := func(t *testing.T, args []string, want string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := run(args, &out, &errOut)
		if code != 2 || !strings.Contains(errOut.String(), want) {
			t.Fatalf("exit %d, stderr %q, want it to mention %q", code, errOut.String(), want)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("a demo ran")
		}
	}
	t.Run("run", func(t *testing.T) {
		reject(t, []string{"run", dir}, "needs one demo file")
	})
	t.Run("cleanup", func(t *testing.T) {
		reject(t, []string{"cleanup", dir}, "needs one demo file")
	})
	t.Run("headless", func(t *testing.T) {
		if isTerminal(os.Stdout) && os.Getenv("CI") == "" {
			t.Skip("stdout is a terminal; a bare directory would open the menu")
		}
		reject(t, []string{dir}, "demo file")
	})
	t.Run("include", func(t *testing.T) {
		reject(t, []string{"list", "--include", "setup", dir}, "one demo file")
	})
	t.Run("report", func(t *testing.T) {
		reject(t, []string{"list", "--report-json", filepath.Join(dir, "r.json"), dir}, "one demo file")
		reject(t, []string{"list", "--report-md", filepath.Join(dir, "r.md"), dir}, "one demo file")
	})
}

func TestListAndBadPlan(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"list", "../../examples/kv-demo.md"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "excludeFromRunAll") {
		t.Fatalf("list: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	bad := filepath.Join(t.TempDir(), "bad.md")
	os.WriteFile(bad, []byte("# x\n\n## 1\n\n```assert\nexit 0\n```\n"), 0o644)
	errOut.Reset()
	if code := run([]string{"run", bad}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "bad.md:5") {
		t.Fatalf("bad plan: exit %d, stderr %q", code, errOut.String())
	}
}

// Running the example's Setup twice, as a reviewer easily does in the TUI,
// must not leave the first run's scratch directory or server behind.
func TestExampleSetupRerunLeavesNothing(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("needs python3")
	}
	src, err := os.ReadFile("../../examples/kv-demo.md")
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Parse("kv-demo.md", src)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := shell.NewPipe("../..", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	r := runner.New(p, sess)
	o := runner.Options{Timeout: 20 * time.Second}
	ctx := context.Background()
	var setup, cleanup *plan.Step
	for _, s := range p.Steps {
		switch s.Kind {
		case plan.KindSetup:
			setup = s
		case plan.KindCleanup:
			cleanup = s
		}
	}
	var dirs, pids []string
	for range 2 {
		if res := r.RunStep(ctx, setup, o, runner.Hooks{}); res.Status != runner.Passed {
			t.Fatalf("setup = %s: %s", res.Status, res.Error)
		}
		v, err := sess.Vars(ctx, []string{"T", "HTTP_PID"})
		if err != nil {
			t.Fatal(err)
		}
		dirs, pids = append(dirs, v["T"]), append(pids, v["HTTP_PID"])
	}
	if res := r.RunStep(ctx, cleanup, o, runner.Hooks{}); res.Status != runner.Passed && res.Status != runner.Unchecked {
		t.Fatalf("cleanup = %s: %s", res.Status, res.Error)
	}
	for i := range dirs {
		if _, err := os.Stat(dirs[i]); err == nil {
			t.Errorf("setup run %d left %s behind", i+1, dirs[i])
		}
		if exec.Command("kill", "-0", pids[i]).Run() == nil {
			t.Errorf("setup run %d left server %s running", i+1, pids[i])
			exec.Command("kill", pids[i]).Run()
		}
	}
	for _, d := range dirs {
		os.RemoveAll(d)
	}
}

// Run records go to a scratch state directory, never the user's, and
// nothing a test does opens the desktop's browser.
func TestMain(m *testing.M) {
	os.Setenv("ROLLATOR_OPEN", "false")
	dir, err := os.MkdirTemp("", "rollator-state-")
	if err != nil {
		panic(err)
	}
	os.Setenv("ROLLATOR_STATE_DIR", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// run --update rewrites the failing expect blocks; the run itself still
// reports the failure, and the next run passes.
func TestRunUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.md")
	os.WriteFile(path, []byte("# x\n\n## 1. Prints\n\n```sh\necho new\n```\n\n```expect\nold\n```\n"), 0o644)
	var out, errOut bytes.Buffer
	if code := run([]string{"run", "--update", path}, &out, &errOut); code != 1 {
		t.Fatalf("first run exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String()+errOut.String(), "updated") {
		t.Errorf("doesn't say what it updated:\n%s%s", out.String(), errOut.String())
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "```expect\nnew\n```") {
		t.Errorf("plan not updated:\n%s", b)
	}
	out.Reset()
	if code := run([]string{"run", path}, &out, &errOut); code != 0 {
		t.Fatalf("second run exit %d\n%s", code, out.String())
	}
}

// An --include that names no step is an error, not a silent no-op.
func TestIncludeUnknownStep(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"run", "--include", "nope", "../../examples/kv-demo.md"}, &out, &errOut); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errOut.String(), `no step matches --include "nope"`) {
		t.Errorf("stderr: %s", errOut.String())
	}
}

// A command that ignores its stop signal: the run says which process is
// left and how to kill it, at the step and again at the end.
func TestRunReportsAStuckCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.md")
	os.WriteFile(path, []byte("# x\n\n## Stubborn\n\n```sh {timeout=500ms}\n(trap '' INT; exec sleep 35)\n```\n"), 0o644)
	var out, errOut bytes.Buffer
	if code := run([]string{"run", path}, &out, &errOut); code != 1 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	m := regexp.MustCompile(`kill -9 (\d+)`).FindStringSubmatch(out.String())
	if m == nil {
		t.Fatalf("no kill -9 in the output:\n%s", out.String())
	}
	pid, _ := strconv.Atoi(m[1])
	defer syscall.Kill(pid, syscall.SIGKILL)
	if !strings.Contains(out.String(), "Command '(trap '' INT; exec sleep 35)' timed out after 500ms. Sending SIGINT (ctrl-c) failed to stop the process (id "+m[1]+")") {
		t.Errorf("step output:\n%s", out.String())
	}
	if want := "rollator: process " + m[1] + " (sleep 35) is still running; 'kill -9 " + m[1] + "' stops it"; !strings.Contains(errOut.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, errOut.String())
	}
}

func TestProgressLine(t *testing.T) {
	for _, c := range []struct {
		timeout, elapsed time.Duration
		want             string
	}{
		{15 * time.Second, 3 * time.Second, "  …  1. Waits"},
		{15 * time.Second, 10500 * time.Millisecond, "  …  1. Waits · times out in 5s"},
		{2 * time.Second, 1 * time.Second, "  …  1. Waits"},
	} {
		if got := progressLine("1. Waits", c.timeout, c.elapsed); got != c.want {
			t.Errorf("%s/%s: %q, want %q", c.elapsed, c.timeout, got, c.want)
		}
	}
}

func TestRunShowsIfFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.md")
	os.WriteFile(path, []byte("# x\n\n## Bad\n\n```sh\nfalse\n```\n\n```if-fails\nIs the server up?\nTry `curl localhost:8080`.\n```\n"), 0o644)
	var out, errOut bytes.Buffer
	run([]string{"run", path}, &out, &errOut)
	if want := "       if it fails: Is the server up?\n                    Try `curl localhost:8080`.\n"; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
}

// NO_COLOR drops colours, not the progress line: on a terminal, rollator
// keeps the line-clearing escapes and strips only the colour codes. Off a
// terminal it strips both.
func TestOutputFor(t *testing.T) {
	in := "\r\033[K  …  1. One\r\033[K  \033[32m✓\033[0m  1. One \033[2m0.1s\033[0m\n"
	for _, c := range []struct {
		terminal bool
		noColor  string
		want     string
	}{
		{true, "", in},
		{true, "1", "\r\033[K  …  1. One\r\033[K  ✓  1. One 0.1s\n"},
		{false, "", "\r  …  1. One\r  ✓  1. One 0.1s\n"},
		{false, "1", "\r  …  1. One\r  ✓  1. One 0.1s\n"},
	} {
		var b bytes.Buffer
		w, progress := outputFor(&b, c.terminal, c.noColor)
		fmt.Fprint(w, in)
		if b.String() != c.want {
			t.Errorf("terminal=%v NO_COLOR=%q: %q, want %q", c.terminal, c.noColor, b.String(), c.want)
		}
		if progress != c.terminal {
			t.Errorf("terminal=%v NO_COLOR=%q: progress %v", c.terminal, c.noColor, progress)
		}
	}
}
