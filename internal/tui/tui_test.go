package tui

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
)

// updating reports whether -update (teatest's flag) was given.
func updating() bool { f := flag.Lookup("update"); return f != nil && f.Value.String() == "true" }

// harness runs the stepper on a plan, in a headless shell.
type harness struct {
	t    *testing.T
	tm   *teatest.TestModel
	r    *runner.Runner
	path string // the plan file
	dir  string // the shell's working directory

	mu  sync.Mutex
	all bytes.Buffer // every screen snapshot taken, for checks over the whole session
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
	m.open = func(string) error { return nil } // nor open a real browser
	if adjust != nil {
		adjust(m)
	}
	h.tm = teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 40))
	return h
}

// wait blocks until the screen shows text.
func (h *harness) wait(text string) {
	h.t.Helper()
	h.waitFor(strconv.Quote(text), func(s string) bool { return strings.Contains(s, text) })
}

// waitFor polls the screen, as the model draws it, until ok accepts it.
// Each snapshot is also kept in h.all, for checks over the whole session.
func (h *harness) waitFor(what string, ok func(screen string) bool) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		if s, got := h.snapshot(); got {
			last = s
			if ok(s) {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s; screen:\n%s", what, last)
}

// snapshot is the screen as drawn now, without styling.
func (h *harness) snapshot() (string, bool) {
	reply := make(chan string, 1)
	h.tm.Send(snapshotMsg{reply})
	select {
	case s := <-reply:
		s = ansi.Strip(s)
		h.mu.Lock()
		h.all.WriteString(s)
		h.mu.Unlock()
		return s, true
	case <-time.After(time.Second):
		return "", false
	}
}

func (h *harness) key(keys ...string) {
	for _, k := range keys {
		switch k {
		case "enter":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		case "shift+enter":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
		case "esc":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
		case "ctrl+c":
			h.tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		case "left":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyLeft})
		case "down":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
		default:
			h.tm.Send(tea.KeyPressMsg{Code: []rune(k)[0], Text: k})
		}
	}
}

func (h *harness) typeText(s string) { h.tm.Type(s) }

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
	h.key("n") // setup, then on to step 1
	h.wait("1 passed")
	h.key("n")
	h.wait("2 passed")
	m := h.quit()
	if s := h.status(m, "greets"); s != runner.Passed {
		t.Fatalf("step 1 = %s", s)
	}
	if m.cur().ID != "look" {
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
	res := m.r.Results["look"]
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
	if res := m.r.Results["look"]; res.Status != runner.Failed || res.Notes != "banner is missing" {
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
	if s := h.status(m, "look"); s != runner.Pending {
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
	if res := m.r.Results["says"]; res.Status != runner.Passed || res.Notes != "accepted output as expect" {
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
	h.wait("no checks in the demo")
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
	if out := m.r.Results["slow"].Blocks[0].Stdout; out != "first\nsecond\n" {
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
	// The session survives an interrupt. (Wait for the step to finish: its
	// command text, "still here" included, shows before it runs.)
	h.key("down", "enter")
	h.wait("1 unchecked")
	m := h.quit()
	if s := h.status(m, "hangs"); s != runner.Errored {
		t.Fatalf("status = %s", s)
	}
}

const withCleanup = "# Demo\n\n" +
	"## Setup\n\n```sh\ntouch setup-ran\n```\n\n" +
	"## 1. Step\n\n```sh\ntrue\n```\n\n" +
	"## Cleanup\n\n```sh\ntouch cleanup-ran\n```\n"

func TestLeaveToMenuOffersCleanupAndSaysSo(t *testing.T) {
	h := startWith(t, withCleanup, func(m *model) { m.leaveToMenu = true })
	h.wait("back to demos")
	h.key("?")
	h.wait("return to the menu")
	h.key("esc")
	h.key("enter")
	h.wait("1 passed")
	h.key("q")
	h.wait("leaving this demo")
	h.key("y")
	fm := h.tm.FinalModel(t, teatest.WithFinalTimeout(15*time.Second)).(*model)
	if _, err := os.Stat(filepath.Join(h.dir, "cleanup-ran")); err != nil {
		t.Fatal("cleanup did not run")
	}
	if s := fm.r.Results["cleanup"].Status; s != runner.Passed {
		t.Fatalf("cleanup = %s", s)
	}
}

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
	if out := m.r.Results["prints"].Blocks[0].Stdout; out != "two\n" {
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
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	got := ansi.Strip(m.render())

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
	if s := h.status(m, "several"); s != runner.Pending {
		t.Fatalf("running single commands changed the step's status to %s", s)
	}
}

func TestRunWholeStepFromCommandFocus(t *testing.T) {
	h := start(t, multi)
	h.wait("enter: run")
	h.key("l", "down", "r")
	h.wait("1 passed")
	m := h.quit()
	if res := m.r.Results["several"]; res.Status != runner.Passed || len(res.Blocks) != 2 {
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
	h.key("l", "R") // run setup from command focus; it passes and moves on
	h.wait("1 passed")
	h.key("c") // copies the whole new step, as from the list
	h.wait("copied")
	h.quit()
	if len(copied) != 1 || copied[0] != "echo a\necho b" {
		t.Fatalf("copied %q", copied)
	}
}

var timingRe = regexp.MustCompile(`\d\d:\d\d:\d\d → \d\d:\d\d:\d\d · (\d+ms|\d+\.\ds|\d+m\d\ds)`)

// waitRe blocks until the screen shows something matching re.
func (h *harness) waitRe(re *regexp.Regexp) {
	h.t.Helper()
	h.waitFor("/"+re.String()+"/", re.MatchString)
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
	if timingRe.MatchString(m.render()) {
		t.Errorf("timing still drawn with timestamps off:\n%s", m.render())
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
	if timingRe.MatchString(h.all.String()) || timingRe.MatchString(m.render()) {
		t.Error("timing drawn with timestamps off")
	}
}

// Keys that run a step: lowercase stays to show the result; n, shift+enter
// and R move on to the next step needing attention, but only after a pass.
func TestRunKeysStayOrMoveOn(t *testing.T) {
	for _, c := range []struct {
		keys []string
		want string // selected step afterwards
	}{
		{[]string{"enter"}, "setup"},
		{[]string{"r"}, "setup"},
		{[]string{"n"}, "greets"},
		{[]string{"shift+enter"}, "greets"},
		{[]string{"R"}, "greets"},
		{[]string{"l", "R"}, "greets"}, // R runs the whole step from the command view too
	} {
		t.Run(strings.Join(c.keys, ","), func(t *testing.T) {
			h := start(t, basic)
			h.wait("enter: run")
			h.key(c.keys...)
			h.wait("1 passed")
			m := h.quit()
			if s := h.status(m, "setup"); s != runner.Passed {
				t.Fatalf("setup = %s", s)
			}
			if got := m.cur().ID; got != c.want {
				t.Errorf("selected %s, want %s", got, c.want)
			}
		})
	}
}

func TestMoveOnKeysStayAfterFailure(t *testing.T) {
	for _, k := range []string{"n", "shift+enter", "R"} {
		t.Run(k, func(t *testing.T) {
			h := start(t, "# x\n\n## 1. Fails\n\n```sh\necho no\n```\n\n```expect\nyes\n```\n\n## 2. Next\n\n```sh\ntrue\n```\n")
			h.wait("enter: run")
			h.key(k)
			h.wait("1 failed")
			m := h.quit()
			if got := m.cur().ID; got != "fails" {
				t.Errorf("selected %s after a failure, want to stay", got)
			}
		})
	}
}

// In the command view, enter runs the picked command and stays; n and
// shift+enter run it and move to the next command, for walking a step
// line by line.
func TestCommandKeysStayOrMoveOn(t *testing.T) {
	for _, c := range []struct {
		key, want string // the command c copies afterwards
	}{
		{"enter", "echo one"},
		{"n", "X=changed"},
		{"shift+enter", "X=changed"},
	} {
		t.Run(c.key, func(t *testing.T) {
			var copied []string
			h := startWith(t, multi, func(m *model) {
				m.copy = func(s string) error { copied = append(copied, s); return nil }
			})
			h.wait("enter: run")
			h.key("l", c.key)
			h.wait("ran the selected command")
			h.key("c")
			h.wait("copied")
			h.quit()
			if len(copied) != 1 || copied[0] != c.want {
				t.Errorf("picked %q afterwards, want %q", copied, c.want)
			}
		})
	}
}

// At the last command, moving on stays put.
func TestCommandMoveOnStopsAtLast(t *testing.T) {
	var copied []string
	h := startWith(t, multi, func(m *model) {
		m.copy = func(s string) error { copied = append(copied, s); return nil }
	})
	h.wait("enter: run")
	h.key("l", "down", "down", "down", "n")
	h.wait("ran the selected command")
	h.key("c")
	h.wait("copied")
	h.quit()
	if len(copied) != 1 || copied[0] != "printf '%s\\n' a \\\n  b" {
		t.Errorf("picked %q", copied)
	}
}

// ? opens a Help screen listing the keys by task, in place of the stepper,
// with rollator's name and home in its header. ? again closes it.
func TestHelpScreen(t *testing.T) {
	h := start(t, basic)
	h.wait("?: help")
	h.key("?")
	h.wait("Help")
	s, _ := h.snapshot()
	for _, want := range []string{
		"rollator", "https://github.com/kjhaber/rollator",
		"Running", "run, then move on", "shift+enter",
		"Moving", "Reviewing", "pass / fail", "timestamps",
		"a", "about rollator",
		"rollator exec",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("help screen lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "1. Greets") {
		t.Errorf("help screen still shows the step list:\n%s", s)
	}
	h.key("?")
	h.wait("1. Greets")
	if s, _ := h.snapshot(); strings.Contains(s, "about rollator") {
		t.Errorf("help still showing after a second ?:\n%s", s)
	}
	h.quit()
}

// esc and q close Help without quitting; keys in Help don't reach the
// stepper (a there opens About, not run-on).
func TestHelpClosesWithoutQuitting(t *testing.T) {
	for _, k := range []string{"esc", "q"} {
		t.Run(k, func(t *testing.T) {
			h := start(t, basic)
			h.wait("?: help")
			h.key("?")
			h.wait("about rollator")
			h.key(k)
			h.wait("1. Greets")
			h.key("n") // the program is still running and takes keys
			h.wait("1 passed")
			m := h.quit()
			if m.mode != modeNormal {
				t.Errorf("mode %v after closing help", m.mode)
			}
		})
	}
}

// From Help, a opens About: the name, the home page and a little walking
// animation. ? goes back to Help; esc closes both.
func TestAboutScreen(t *testing.T) {
	h := start(t, basic)
	h.wait("?: help")
	h.key("?")
	h.wait("about rollator")
	h.key("a")
	h.wait("About")
	first, _ := h.snapshot()
	for _, want := range []string{"rollator", "https://github.com/kjhaber/rollator"} {
		if !strings.Contains(first, want) {
			t.Errorf("about screen lacks %q:\n%s", want, first)
		}
	}
	h.waitFor("the walker to move", func(s string) bool { return strings.Contains(s, "About") && s != first })

	h.key("?")
	h.wait("about rollator")
	h.key("a")
	h.wait("About")
	h.key("esc")
	h.wait("1. Greets")
	m := h.quit()
	if m.r.Results["setup"].Status != runner.Pending {
		t.Errorf("a in Help ran the plan: setup = %s", m.r.Results["setup"].Status)
	}
}

// Help works while a step runs, and ctrl+c there still interrupts it.
func TestHelpWhileRunning(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Hangs\n\n```sh\nsleep 30\n```\n")
	h.wait("?: help")
	h.key("enter")
	h.wait("ctrl+c: interrupt")
	h.key("?")
	h.wait("about rollator")
	h.key("ctrl+c")
	h.waitRe(regexp.MustCompile(`1 errored|1 failed`))
	m := h.quit()
	if m.mode != modeNormal {
		t.Errorf("mode %v after ctrl+c in help", m.mode)
	}
}

// Every frame of the walker fits the width it's given and keeps the same
// height, so the About screen doesn't jump; and the frames move.
func TestWalkerFrames(t *testing.T) {
	for _, w := range []int{20, 40, 80, 150} {
		seen := map[string]bool{}
		var height int
		for f := range 200 {
			lines := walker(f, w)
			if f == 0 {
				height = len(lines)
			}
			if len(lines) != height {
				t.Fatalf("width %d frame %d: %d lines, want %d", w, f, len(lines), height)
			}
			for _, l := range lines {
				if n := lipgloss.Width(l); n > w {
					t.Fatalf("width %d frame %d: line %q is %d wide", w, f, l, n)
				}
			}
			seen[strings.Join(lines, "\n")] = true
		}
		if len(seen) < 10 {
			t.Errorf("width %d: only %d distinct frames", w, len(seen))
		}
	}
}

// A signal (SIGTERM, SIGHUP...) quits the stepper at once when idle. It
// doesn't run cleanup itself: the caller does, in whatever shell still
// works.
func TestSignalQuitsWhenIdle(t *testing.T) {
	h := start(t, "# Demo\n\n## Setup\n\n```sh\nX=1\n```\n\n## Cleanup\n\n```sh\necho bye\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("1 passed")
	h.tm.Send(signalMsg{})
	fm := h.tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model)
	if !fm.signalled {
		t.Error("model doesn't record the signal")
	}
	if s := fm.r.Results["cleanup"].Status; s != runner.Pending {
		t.Errorf("cleanup = %s; the stepper shouldn't run it on a signal", s)
	}
}

// A signal during a step interrupts it, waits for the shell to be free,
// then quits.
func TestSignalInterruptsARunningStep(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Hangs\n\n```sh\nsleep 30\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("ctrl+c: interrupt")
	begin := time.Now()
	h.tm.Send(signalMsg{})
	fm := h.tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model)
	if time.Since(begin) > 5*time.Second {
		t.Errorf("took %s to quit", time.Since(begin))
	}
	if fm.running != "" {
		t.Errorf("quit with %q still running", fm.running)
	}
	if s := fm.r.Results["hangs"].Status; s != runner.Errored {
		t.Errorf("step = %s, want errored (interrupted)", s)
	}
}

// age makes the running block look older than it is, so a test needn't
// wait out a timeout.
func (h *harness) age(d time.Duration) {
	h.tm.Send(adjustMsg(func(m *model) { m.skew += d }))
}

// The footer counts down to a block's timeout, then says it's past it;
// nothing stops the command until the person does.
func TestTimeoutCountdown(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Waits\n\n```sh {timeout=15s}\nsleep 30\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("ctrl+c: interrupt")
	h.age(11 * time.Second)
	h.waitRe(regexp.MustCompile(`times out in [1-4]s`))
	h.age(5 * time.Second)
	h.wait("past its 15s timeout")
	h.key("ctrl+c")
	h.wait("errored")
	h.quit()
}

// A command that ignores Ctrl-C: the stepper says what's still running
// and K kills it, so the shell is free again.
func TestStuckCommandAndK(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Stubborn\n\n```sh\n(trap '' INT; exec sleep 33)\n```\n\n## 2. After\n\n```sh\necho still here\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("ctrl+c: interrupt")
	h.key("ctrl+c")
	h.waitRe(regexp.MustCompile(`still running · K: kill -9 \d+`))
	h.key("down", "enter")
	h.wait("2 errored") // the shell is busy
	h.waitRe(regexp.MustCompile(`still running · K: kill -9 \d+`))
	h.key("K")
	h.waitRe(regexp.MustCompile(`sent kill -9 to \d+`))
	h.waitFor("shell free", func(string) bool { return len(h.r.Stuck()) == 0 })
	h.key("enter")
	h.wait("1 unchecked")
	m := h.quit()
	if out := m.r.Results["after"].Blocks[0].Stdout; out != "still here\n" {
		t.Errorf("after: %q", out)
	}
}

// A failed block shows the plan's if-fails advice under its checks.
func TestIfFailsShows(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Bad\n\n```sh\nfalse\n```\n\n```if-fails\nIs the server up?\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("if it fails")
	h.wait("Is the server up?")
	h.quit()
}

// The detail pane renders a step's Markdown: code spans, lists and links,
// and the screen matches the prose golden.
func TestStepProseRendersMarkdown(t *testing.T) {
	src := "# Demo\n\n## 1. Read\n\n" + proseSrc
	h := start(t, src)
	h.wait("enter: run")
	h.wait("put a value")
	s, ok := h.snapshot()
	if !ok {
		t.Fatal("no screen")
	}
	for _, raw := range []string{"`store`", "[docs](https://example.com/store)", "### Keep", "```"} {
		if strings.Contains(s, raw) {
			t.Errorf("raw markdown %q on screen:\n%s", raw, s)
		}
	}
	for _, want := range []string{"store", "• put a value", "• get it back", "docs", "https://example.com/store", "Keep it", "echo hello"} {
		if !strings.Contains(s, want) {
			t.Errorf("screen missing %q:\n%s", want, s)
		}
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "plan.md")
	os.WriteFile(path, []byte(src), 0o644)
	p, err := plan.Parse(path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := shell.NewPipe(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	m := newModel(runner.New(p, sess), runner.Options{})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	got := ansi.Strip(m.render())
	golden := filepath.Join("testdata", "prose.golden")
	if updating() {
		os.WriteFile(golden, []byte(got), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/tui -run TestStepProseRendersMarkdown -update)", err)
	}
	if got != string(want) {
		t.Fatalf("prose layout changed (run with -update if intended):\n--- got\n%s\n--- want\n%s", got, want)
	}
}

// if-fails guidance is Markdown too: a code span is not shown raw.
func TestIfFailsRendersMarkdown(t *testing.T) {
	h := start(t, "# Demo\n\n## 1. Bad\n\n```sh\nfalse\n```\n\n```if-fails\nTry `curl localhost:8080`.\n```\n")
	h.wait("enter: run")
	h.key("enter")
	h.wait("if it fails")
	h.wait("curl localhost:8080")
	s, ok := h.snapshot()
	if !ok {
		t.Fatal("no screen")
	}
	if strings.Contains(s, "`curl localhost:8080`") {
		t.Fatalf("if-fails kept the code span raw:\n%s", s)
	}
	h.quit()
}

// o opens the last URL or existing file the step printed: a single
// command's output while it's shown, else the step's.
func TestOpenPrintedTarget(t *testing.T) {
	shot := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(shot, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "# x\n\n## 1. Prints\n\n```sh\necho 'see http://127.0.0.1:8000/a, then'\necho \"saved " + shot + "\"\n```\n\n" +
		"## 2. Url only\n\n```sh\necho 'browse: http://127.0.0.1:9/x/'\necho 'not this: /no/such/file.png'\n```\n\n" +
		"## 3. Nothing\n\n```sh\necho plain\n```\n"
	var opened []string
	h := startWith(t, src, func(m *model) {
		m.open = func(s string) error { opened = append(opened, s); return nil }
	})
	h.wait("enter: run")
	h.key("o")
	h.wait("nothing to open")
	h.key("l", "enter") // just the first command
	h.wait("ran the selected command")
	h.key("o")
	h.wait("opened http://127.0.0.1:8000/a")
	h.key("r") // the whole step
	h.wait("1 unchecked")
	h.key("o")
	h.wait("opened " + shot)
	h.key("esc", "down", "enter")
	h.wait("2 unchecked")
	h.key("o")
	h.wait("opened http://127.0.0.1:9/x/")
	h.key("down", "enter")
	h.wait("3 unchecked")
	h.key("o")
	h.wait("nothing to open")
	h.quit()
	want := []string{"http://127.0.0.1:8000/a", shot, "http://127.0.0.1:9/x/"}
	if !reflect.DeepEqual(opened, want) {
		t.Fatalf("opened %q, want %q", opened, want)
	}
}

func TestOpenFailureShown(t *testing.T) {
	h := startWith(t, "# x\n\n## 1. Prints\n\n```sh\necho http://127.0.0.1:1/\n```\n", func(m *model) {
		m.open = func(string) error { return errors.New("no opener") }
	})
	h.wait("enter: run")
	h.key("enter")
	h.wait("1 unchecked")
	h.key("o")
	h.wait("open failed: no opener")
	h.quit()
}

func TestHelpListsOpen(t *testing.T) {
	if s := strings.Join((&model{}).helpLines(), "\n"); !strings.Contains(s, "open the last URL or file the step printed") {
		t.Fatalf("Help doesn't list o:\n%s", s)
	}
}

// o opens what the step printed as shown, redacted: a secret in a URL
// never reaches the footer or the browser.
func TestOpenNeverLeaksSecrets(t *testing.T) {
	tokFile := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(tokFile, []byte("s3cr3t-demo-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := "---\nrollator:\n  redact: [TOK]\n---\n# x\n\n## Setup\n\n```sh\nTOK=$(cat '" + tokFile + "')\n```\n\n" +
		"## 1. Link\n\n```sh\necho \"http://127.0.0.1:1/?t=$TOK\"\n```\n"
	var opened []string
	h := startWith(t, src, func(m *model) {
		m.open = func(s string) error { opened = append(opened, s); return nil }
	})
	h.wait("enter: run")
	h.key("n")
	h.wait("1 passed")
	h.key("enter")
	h.wait("1 unchecked")
	h.key("o")
	h.wait("opened http://127.0.0.1:1/?t=[REDACTED:TOK]")
	h.quit()
	if len(opened) != 1 || strings.Contains(opened[0], "s3cr3t") {
		t.Fatalf("opened %q", opened)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if strings.Contains(h.all.String(), "s3cr3t-demo-token") {
		t.Fatal("the secret reached the screen")
	}
}

func TestLastTarget(t *testing.T) {
	for in, want := range map[string]string{
		"see http://x/a, then":                 "http://x/a",
		"(http://x/a_(b))":                     "http://x/a_(b)",
		"link: <https://x/y>.":                 "https://x/y",
		"t=http://x/?t=[REDACTED:TOK]":         "",
		"go to http://x/?t=[REDACTED:TOK] now": "http://x/?t=[REDACTED:TOK]",
		"nothing here":                         "",
		"'/no/such/file.png'":                  "",
	} {
		if got := lastTarget(in); got != want {
			t.Errorf("lastTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

const introduced = "# Demo: greetings\n\n" +
	"This demo shows the greeter saying hello, then asks you to look it over.\n\n" +
	"## Setup\n\n```sh\nX=hello\n```\n\n" +
	"## 1. Greets\n\n```sh\necho \"$X\"\n```\n\n```expect\nhello\n```\n\n" +
	"## 2. Look\n\nCheck it by eye.\n"

// The prose under the title is the demo's introduction: the stepper opens
// on it, and it has no status, so the counts and the report leave it out.
func TestIntroductionOpensFirst(t *testing.T) {
	h := start(t, introduced)
	h.wait("This demo shows the greeter saying hello")
	s, _ := h.snapshot()
	if !strings.Contains(s, "Introduction") {
		t.Fatalf("no Introduction row:\n%s", s)
	}
	if strings.Contains(s, "4 pending") || !strings.Contains(s, "3 pending") {
		t.Errorf("counts should leave the introduction out:\n%s", s)
	}
	h.key("enter") // begins: selects Setup, runs nothing
	h.wait("X=hello")
	m := h.quit()
	if m.intro || m.cur().ID != "setup" {
		t.Fatalf("after enter: intro=%v selected %s, want setup", m.intro, m.cur().ID)
	}
	if s := h.status(m, "setup"); s != runner.Pending {
		t.Errorf("setup = %s: enter on the introduction should only begin", s)
	}
	if n := len(m.r.Report(m.opts, m.start).Steps); n != 3 {
		t.Errorf("report has %d steps, want 3 (no introduction)", n)
	}
}

// ↑ from the first step goes back to the introduction; ↓ leaves it.
func TestIntroductionUpAndDown(t *testing.T) {
	h := start(t, introduced)
	h.wait("This demo shows the greeter")
	h.key("down")
	h.wait("X=hello")
	h.key("k")
	h.wait("This demo shows the greeter")
	m := h.quit()
	if !m.intro {
		t.Fatal("↑ from the first step should select the introduction")
	}
}

// n and a work from the introduction as from the first step.
func TestRunOnFromIntroduction(t *testing.T) {
	h := start(t, introduced)
	h.wait("This demo shows the greeter")
	h.key("a")
	h.wait("manual step: follow it")
	m := h.quit()
	if s := h.status(m, "greets"); s != runner.Passed {
		t.Fatalf("greets = %s", s)
	}
	if m.intro || m.cur().ID != "look" {
		t.Errorf("selected intro=%v %s, want look", m.intro, m.cur().ID)
	}
}

// Keys that judge or change a step do nothing on the introduction.
func TestIntroductionTakesNoVerdict(t *testing.T) {
	h := start(t, introduced)
	h.wait("This demo shows the greeter")
	h.key("s")
	h.wait("introduction: enter to begin")
	h.key("p")
	h.wait("introduction: enter to begin")
	m := h.quit()
	if !m.intro {
		t.Fatal("left the introduction")
	}
	for _, id := range []string{"setup", "greets", "look"} {
		if s := h.status(m, id); s != runner.Pending {
			t.Errorf("%s = %s, want pending", id, s)
		}
	}
}

// A demo without prose under its title has no introduction: it opens on
// its first step, as before.
func TestNoIntroductionWithoutProse(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	s, _ := h.snapshot()
	if strings.Contains(s, "Introduction") {
		t.Fatalf("Introduction row without intro prose:\n%s", s)
	}
	h.key("k") // already at the top
	m := h.quit()
	if m.intro || m.cur().ID != "setup" {
		t.Fatalf("intro=%v selected %s, want setup", m.intro, m.cur().ID)
	}
}

func TestIntroLayoutGolden(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.md")
	os.WriteFile(path, []byte(introduced), 0o644)
	p, _ := plan.Parse(path, []byte(introduced))
	sess, err := shell.NewPipe(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	m := newModel(runner.New(p, sess), runner.Options{})
	m.plain = true
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	got := ansi.Strip(m.render())

	golden := filepath.Join("testdata", "intro.golden")
	if updating() {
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
