package tui

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/exp/teatest"
	"github.com/muesli/termenv"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
)

// updating reports whether -update (teatest's flag) was given.
func updating() bool { f := flag.Lookup("update"); return f != nil && f.Value.String() == "true" }

func init() { lipgloss.SetColorProfile(termenv.Ascii) }

// harness runs the stepper on a plan, in a headless shell.
type harness struct {
	t    *testing.T
	tm   *teatest.TestModel
	r    *runner.Runner
	path string // the plan file
	dir  string // the shell's working directory

	mu   sync.Mutex
	all  bytes.Buffer // everything the program has drawn
	seen int          // how much of all earlier waits used up
}

func start(t *testing.T, src string) *harness { t.Helper(); return startWith(t, src, nil) }

// startWith is start, letting the test adjust the model first.
func startWith(t *testing.T, src string, adjust func(*model)) *harness {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := plan.Parse(path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := shell.NewPipe(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	r := runner.New(p, sess)
	h := &harness{t: t, r: r, path: path, dir: dir}
	m := newModel(r, runner.Options{Timeout: 20 * time.Second})
	m.copy = func(string) error { return nil } // never touch the real clipboard
	if adjust != nil {
		adjust(m)
	}
	h.tm = teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 40))
	return h
}

// wait blocks until text appears in what the program draws next.
func (h *harness) wait(text string) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	buf := make([]byte, 64<<10)
	for time.Now().Before(deadline) {
		n, _ := h.tm.Output().Read(buf)
		h.mu.Lock()
		h.all.Write(buf[:n])
		if i := strings.Index(h.all.String()[h.seen:], text); i >= 0 {
			h.seen += i + len(text)
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		if n == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	h.t.Fatalf("timed out waiting for %q; screen so far:\n%s", text, tail(h.all.String(), 3000))
}

func (h *harness) key(keys ...string) {
	for _, k := range keys {
		switch k {
		case "enter":
			h.tm.Send(tea.KeyMsg{Type: tea.KeyEnter})
		case "esc":
			h.tm.Send(tea.KeyMsg{Type: tea.KeyEsc})
		case "ctrl+c":
			h.tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
		case "left":
			h.tm.Send(tea.KeyMsg{Type: tea.KeyLeft})
		case "down":
			h.tm.Send(tea.KeyMsg{Type: tea.KeyDown})
		default:
			h.tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		}
	}
}

func (h *harness) typeText(s string) { h.tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }

// quit ends the program and returns the final model.
func (h *harness) quit() *model {
	h.t.Helper()
	h.key("q")
	fm := h.tm.FinalModel(h.t, teatest.WithFinalTimeout(15*time.Second))
	io.Copy(&h.all, h.tm.FinalOutput(h.t))
	return fm.(*model)
}

func (h *harness) status(m *model, id string) runner.Status { return m.r.Results[id].Status }

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

const basic = "# Demo\n\n" +
	"## Setup\n\n```sh\nX=hello\n```\n\n" +
	"## 1. Greets\n\n```sh\necho \"$X\"\n```\n\n```expect\nhello\n```\n\n" +
	"## 2. Look\n\nCheck it by eye.\n"

func TestRunStepsOneAtATime(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.key("enter") // setup
	h.wait("1 passed")
	h.key("enter") // the selection moved on to step 1
	h.wait("2 passed")
	m := h.quit()
	if s := h.status(m, "1-greets"); s != runner.Passed {
		t.Fatalf("step 1 = %s", s)
	}
	if m.cur().ID != "2-look" {
		t.Errorf("selected %s, want the next step needing attention", m.cur().ID)
	}
}

func TestRunOnStopsAtManualStepThenVerdict(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.key("a")
	h.wait("manual step: follow it")
	h.key("p")
	h.wait("add notes")
	h.typeText("looks right")
	h.key("enter")
	h.wait("verdict recorded")
	m := h.quit()
	res := m.r.Results["2-look"]
	if res.Status != runner.Passed || res.Verdict != "pass" || res.Notes != "looks right" {
		t.Fatalf("manual step = %+v", res)
	}
}

func TestFailVerdictWithNotes(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.key("down", "down", "f")
	h.wait("add notes")
	h.typeText("banner is missing")
	h.key("enter")
	h.wait("verdict recorded")
	m := h.quit()
	if res := m.r.Results["2-look"]; res.Status != runner.Failed || res.Notes != "banner is missing" {
		t.Fatalf("got %+v", res)
	}
}

func TestNotesCanBeCancelled(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.key("down", "down", "p")
	h.wait("add notes")
	h.key("esc")
	h.wait("cancelled")
	m := h.quit()
	if s := h.status(m, "2-look"); s != runner.Pending {
		t.Fatalf("status = %s, want pending", s)
	}
}

func TestFailureShowsDiffAndAcceptRewritesPlan(t *testing.T) {
	src := "# Demo\n\n## 1. Says no\n\n```sh\necho no\n```\n\n```expect\nyes\n```\n"
	h := start(t, src)
	h.wait("enter: run")
	h.key("enter")
	h.wait("✗ expect")
	h.wait("failed:")
	h.key("u")
	h.wait("wrote expect block")
	m := h.quit()
	if res := m.r.Results["1-says-no"]; res.Status != runner.Passed || res.Notes != "accepted output as expect" {
		t.Fatalf("after accept: %+v", res)
	}
	b, _ := os.ReadFile(h.path)
	if want := "```expect\nno\n```"; !strings.Contains(string(b), want) {
		t.Fatalf("plan not rewritten:\n%s", b)
	}
}

func TestAcceptAddsExpectToUncheckedStep(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Prints\n\n```sh\necho fresh\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("no checks in the plan")
	h.key("u")
	h.wait("wrote expect block")
	h.quit()
	b, _ := os.ReadFile(h.path)
	if want := "echo fresh\n```\n\n```expect\nfresh\n```"; !strings.Contains(string(b), want) {
		t.Fatalf("plan:\n%s", b)
	}
}

func TestSkip(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.key("s")
	h.wait("1 skipped")
	m := h.quit()
	if s := h.status(m, "setup"); s != runner.Skipped {
		t.Fatalf("setup = %s", s)
	}
}

func TestLiveOutputWhileRunning(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Slow\n\n```sh\necho first\nsleep 1.5\necho second\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("output (running…)")
	h.wait("first")
	h.wait("output (exit 0)")
	m := h.quit()
	if out := m.r.Results["1-slow"].Blocks[0].Stdout; out != "first\nsecond\n" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestInterrupt(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Hangs\n\n```sh\nsleep 30\n```\n\n## 2. After\n\n```sh\necho still here\n```\n")
	h.wait("enter: run")
	began := time.Now()
	h.key("enter")
	h.wait("ctrl+c: interrupt")
	h.key("ctrl+c")
	h.wait("errored")
	if time.Since(began) > 10*time.Second {
		t.Fatal("interrupt took too long")
	}
	// The session survives an interrupt.
	h.key("down", "enter")
	h.wait("still here")
	m := h.quit()
	if s := h.status(m, "1-hangs"); s != runner.Errored {
		t.Fatalf("status = %s", s)
	}
}

const withCleanup = "# Demo\n\n" +
	"## Setup\n\n```sh\ntouch setup-ran\n```\n\n" +
	"## 1. Step\n\n```sh\ntrue\n```\n\n" +
	"## Cleanup\n\n```sh\ntouch cleanup-ran\n```\n"

func TestQuitRunsCleanupWhenAsked(t *testing.T) {
	h := start(t, withCleanup)
	h.wait("enter: run")
	h.key("enter")
	h.wait("1 passed")
	h.key("q")
	h.wait("Run cleanup before quitting?")
	h.key("y")
	fm := h.tm.FinalModel(t, teatest.WithFinalTimeout(15*time.Second)).(*model)
	if _, err := os.Stat(filepath.Join(h.dir, "cleanup-ran")); err != nil {
		t.Fatal("cleanup did not run")
	}
	if s := fm.r.Results["cleanup"].Status; s != runner.Passed {
		t.Fatalf("cleanup = %s", s)
	}
}

func TestQuitWithoutCleanup(t *testing.T) {
	h := start(t, withCleanup)
	h.wait("enter: run")
	h.key("enter")
	h.wait("1 passed")
	h.key("q")
	h.wait("Run cleanup before quitting?")
	h.key("n")
	h.tm.FinalModel(t, teatest.WithFinalTimeout(15*time.Second))
	if _, err := os.Stat(filepath.Join(h.dir, "cleanup-ran")); err == nil {
		t.Fatal("cleanup ran after n")
	}
}

func TestQuitWithNothingRunDoesNotAsk(t *testing.T) {
	h := start(t, withCleanup)
	h.wait("enter: run")
	h.quit() // FinalModel would time out if it asked
	if _, err := os.Stat(filepath.Join(h.dir, "cleanup-ran")); err == nil {
		t.Fatal("cleanup ran though nothing else did")
	}
}

func TestEditRunsEditedCopyOnly(t *testing.T) {
	editor := filepath.Join(t.TempDir(), "editor.sh")
	os.WriteFile(editor, []byte("#!/bin/sh\nperl -pi -e 's/echo one/echo two/' \"$1\"\n"), 0o755)
	t.Setenv("VISUAL", editor)
	src := "# Demo\n\n## 1. Prints\n\n```sh\necho one\n```\n"
	h := start(t, src)
	h.wait("enter: run")
	h.key("e")
	h.wait("output (exit 0)")
	m := h.quit()
	if out := m.r.Results["1-prints"].Blocks[0].Stdout; out != "two\n" {
		t.Fatalf("ran %q, want the edited command's output", out)
	}
	if b, _ := os.ReadFile(h.path); string(b) != src {
		t.Fatalf("plan file changed:\n%s", b)
	}
}

func TestSecretsNeverDrawn(t *testing.T) {
	src := "---\nrollator:\n  redact: [TOK]\n---\n# Demo\n\n" +
		"## Setup\n\n```sh\nTOK=$(printf 'hunter%s' 2)\n```\n\n" +
		"## 1. Leaks\n\n```sh\necho \"tok=$TOK\"\necho \"err=$TOK\" >&2\n```\n"
	h := start(t, src)
	h.wait("enter: run")
	h.key("a")
	h.wait("tok=[REDACTED:TOK]")
	h.wait("err=[REDACTED:TOK]")
	h.quit()
	if strings.Contains(h.all.String(), "hunter2") {
		t.Fatal("secret drawn on screen")
	}
}

// The layout, as drawn before anything runs.
func TestLayoutGolden(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.md")
	os.WriteFile(path, []byte(basic), 0o644)
	p, _ := plan.Parse(path, []byte(basic))
	sess, err := shell.NewPipe(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	m := newModel(runner.New(p, sess), runner.Options{})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	got := m.View()

	golden := filepath.Join("testdata", "layout.golden")
	if updating() {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile(golden, []byte(got), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/tui -run Golden -update)", err)
	}
	if got != string(want) {
		t.Fatalf("layout changed (run with -update if intended):\n--- got\n%s\n--- want\n%s", got, want)
	}
}

const multi = "# Demo\n\n## 1. Several commands\n\n" +
	"```sh\necho one\n# a comment\nX=changed\necho \"x=$X\"\n```\n\n" +
	"```sh\nprintf '%s\\n' a \\\n  b\n```\n\n```expect\na\nb\n```\n"

func TestRunOneCommandAtATime(t *testing.T) {
	h := start(t, multi)
	h.wait("enter: run")
	h.key("l") // into the step's commands; the first is selected
	h.wait("▸")
	h.key("down", "enter") // X=changed, alone
	h.wait("ran the selected command")
	h.key("down", "enter") // echo "x=$X": the shell kept X
	h.wait("x=changed")
	m := h.quit()
	if s := h.status(m, "1-several-commands"); s != runner.Pending {
		t.Fatalf("running single commands changed the step's status to %s", s)
	}
}

func TestRunWholeStepFromCommandFocus(t *testing.T) {
	h := start(t, multi)
	h.wait("enter: run")
	h.key("l", "down", "r")
	h.wait("1 passed")
	m := h.quit()
	if res := m.r.Results["1-several-commands"]; res.Status != runner.Passed || len(res.Blocks) != 2 {
		t.Fatalf("got %+v", res)
	}
}

func TestCopyCommands(t *testing.T) {
	var copied []string
	h := startWith(t, multi, func(m *model) {
		m.copy = func(s string) error { copied = append(copied, s); return nil }
	})
	h.wait("enter: run")
	h.key("c") // the whole step
	h.wait("copied")
	h.key("l", "down", "down", "down", "c") // the two-line printf in the second block
	h.wait("copied 2 lines")
	h.key("esc", "c") // back in the list: the whole step again
	h.wait("copied")
	h.quit()
	want := []string{
		"echo one\n# a comment\nX=changed\necho \"x=$X\"\nprintf '%s\\n' a \\\n  b",
		"printf '%s\\n' a \\\n  b",
		"echo one\n# a comment\nX=changed\necho \"x=$X\"\nprintf '%s\\n' a \\\n  b",
	}
	if len(copied) != len(want) {
		t.Fatalf("copied %q", copied)
	}
	for i := range want {
		if copied[i] != want[i] {
			t.Errorf("copy %d = %q, want %q", i, copied[i], want[i])
		}
	}
}

func TestCommandFocusNeedsCommands(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.key("down", "down", "l") // step 2 is manual
	h.wait("no commands")
	h.quit()
}

// When a passing step moves the selection on, focus returns to the steps.
func TestAdvanceReturnsFocusToSteps(t *testing.T) {
	var copied []string
	src := "# Demo\n\n## Setup\n\n```sh\ntrue\n```\n\n## 1. Two\n\n```sh\necho a\necho b\n```\n"
	h := startWith(t, src, func(m *model) {
		m.copy = func(s string) error { copied = append(copied, s); return nil }
	})
	h.wait("enter: run")
	h.key("l", "r") // run setup from command focus; it passes and moves on
	h.wait("1 passed")
	h.key("c") // copies the whole new step, as from the list
	h.wait("copied")
	h.quit()
	if len(copied) != 1 || copied[0] != "echo a\necho b" {
		t.Fatalf("copied %q", copied)
	}
}

var timingRe = regexp.MustCompile(`\d\d:\d\d:\d\d → \d\d:\d\d:\d\d · (\d+ms|\d+\.\ds|\d+m\d\ds)`)

// waitRe blocks until the program draws something matching re.
func (h *harness) waitRe(re *regexp.Regexp) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	buf := make([]byte, 64<<10)
	for time.Now().Before(deadline) {
		n, _ := h.tm.Output().Read(buf)
		h.mu.Lock()
		h.all.Write(buf[:n])
		if loc := re.FindStringIndex(h.all.String()[h.seen:]); loc != nil {
			h.seen += loc[1]
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		if n == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	h.t.Fatalf("timed out waiting for /%s/; screen so far:\n%s", re, tail(h.all.String(), 3000))
}

func TestTimesShownAndToggled(t *testing.T) {
	var shellTimes []bool
	h := startWith(t, "# x\n\n## 1. Prints\n\n```sh\necho hi\n```\n", func(m *model) {
		m.setShellTimes = func(on bool) { shellTimes = append(shellTimes, on) }
	})
	h.wait("enter: run")
	h.key("enter")
	h.waitRe(timingRe) // next to the block's output; an unchecked step stays selected
	h.key("t")
	h.wait("timestamps off")
	h.key("t")
	h.wait("timestamps on")
	h.key("t")
	h.wait("timestamps off")
	m := h.quit()
	if timingRe.MatchString(m.View()) {
		t.Errorf("timing still drawn with timestamps off:\n%s", m.View())
	}
	if want := []bool{false, true, false}; !reflect.DeepEqual(shellTimes, want) {
		t.Errorf("shell pane told %v, want %v", shellTimes, want)
	}
}

func TestTimesOffFromTheStart(t *testing.T) {
	var shellTimes []bool
	h := startWith(t, basic, func(m *model) {
		m.setShellTimes = func(on bool) { shellTimes = append(shellTimes, on) }
		m.times = false
	})
	h.wait("enter: run")
	h.key("enter")
	h.wait("1 passed")
	m := h.quit()
	if timingRe.MatchString(h.all.String()) || timingRe.MatchString(m.View()) {
		t.Error("timing drawn with timestamps off")
	}
}
