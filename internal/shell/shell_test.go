package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type factory func(t *testing.T, dir string) Session

func backends(t *testing.T) map[string]factory {
	m := map[string]factory{
		"pipe": func(t *testing.T, dir string) Session {
			s, err := NewPipe(dir, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			return s
		},
	}
	if _, err := exec.LookPath("tmux"); err == nil && os.Getenv("ROLLATOR_SKIP_TMUX") == "" {
		m["tmux"] = func(t *testing.T, dir string) Session {
			name := "rollator-test-" + strings.ReplaceAll(t.Name(), "/", "-")
			if out, err := exec.Command("tmux", "new-session", "-d", "-s", name, "-x", "120", "-y", "40").CombinedOutput(); err != nil {
				t.Skipf("tmux: %v %s", err, out)
			}
			t.Cleanup(func() { exec.Command("tmux", "kill-session", "-t", name).Run() })
			s, err := NewTmux(dir, t.TempDir(), name+":")
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
	}
	return m
}

func run(t *testing.T, s Session, code string) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := s.Run(ctx, code)
	if err != nil {
		t.Fatalf("run %q: %v", code, err)
	}
	return r
}

func TestSession(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			s := mk(t, work)
			defer s.Close()

			r := run(t, s, "echo out; echo err >&2; pwd")
			if r.Stdout() != "out\n"+mustReal(t, work)+"\n" || r.Stderr() != "err\n" || r.Exit != 0 {
				t.Fatalf("got stdout=%q stderr=%q exit=%d", r.Stdout(), r.Stderr(), r.Exit)
			}

			// State carries across runs: exported and plain variables,
			// functions, and the working directory.
			run(t, s, "export A=1; B=2; greet() { echo \"hi $1\"; }; mkdir -p sub; cd sub")
			r = run(t, s, "echo \"$A $B\"; greet you; basename \"$PWD\"")
			if r.Stdout() != "1 2\nhi you\nsub\n" {
				t.Fatalf("state lost: %q", r.Stdout())
			}

			// The block's exit status is its last command's.
			if r := run(t, s, "false"); r.Exit != 1 {
				t.Fatalf("exit = %d", r.Exit)
			}

			// stdin is /dev/null, so a stray reader can't eat the shell's input.
			if r := run(t, s, "cat; echo after"); r.Stdout() != "after\n" {
				t.Fatalf("stdin: %q", r.Stdout())
			}

			// A background job doesn't hold the step open.
			if r := run(t, s, "(sleep 30 > /dev/null 2>&1 &); echo started"); r.Stdout() != "started\n" {
				t.Fatalf("background: %q", r.Stdout())
			}

			// A timeout interrupts the block; the session survives it.
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_, err := s.Run(ctx, "sleep 20")
			cancel()
			if err == nil {
				t.Fatal("want timeout error")
			}
			if r := run(t, s, "echo \"$A\""); r.Stdout() != "1\n" {
				t.Fatalf("after timeout: %q", r.Stdout())
			}
		})
	}
}

func TestSessionExitKillsShell(t *testing.T) {
	s, err := NewPipe(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Run(ctx, "exit 3"); err == nil || !strings.Contains(err.Error(), "shell exited") {
		t.Fatalf("want shell exited error, got %v", err)
	}
}

func TestVars(t *testing.T) {
	s, err := NewPipe(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run(t, s, "TOK=s3cret; export B=http://x")
	got, err := s.Vars(context.Background(), []string{"TOK", "B", "MISSING"})
	if err != nil {
		t.Fatal(err)
	}
	if got["TOK"] != "s3cret" || got["B"] != "http://x" || got["MISSING"] != "" {
		t.Fatalf("vars = %v", got)
	}
}

func mustReal(t *testing.T, p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Reading variables (for redaction) must never show their values in the
// person's terminal.
func TestTmuxVarsAreNotShown(t *testing.T) {
	mk, ok := backends(t)["tmux"]
	if !ok {
		t.Skip("no tmux")
	}
	s := mk(t, t.TempDir()).(*Tmux)
	defer s.Close()
	run(t, s, "SECRET=topsecret-value")
	got, err := s.Vars(context.Background(), []string{"SECRET"})
	if err != nil || got["SECRET"] != "topsecret-value" {
		t.Fatalf("vars = %v, %v", got, err)
	}
	time.Sleep(300 * time.Millisecond)
	screen, _ := exec.Command("tmux", "capture-pane", "-p", "-S", "-", "-t", s.Pane).Output()
	if strings.Count(string(screen), "topsecret-value") > 1 { // once: the assignment itself, shown as the block's code
		t.Fatalf("secret shown in pane:\n%s", screen)
	}
	if strings.Contains(string(screen), "cmd.sh") {
		t.Errorf("pane shows rollator's plumbing:\n%s", screen)
	}
}

// The shell pane opens below the pane rollator runs in, not beside it.
func TestTmuxPaneOpensBelow(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	name := "rollator-test-below"
	if out, err := exec.Command("tmux", "new-session", "-d", "-s", name, "-x", "120", "-y", "40").CombinedOutput(); err != nil {
		t.Skipf("tmux: %v %s", err, out)
	}
	defer exec.Command("tmux", "kill-session", "-t", name).Run()
	orig, _ := exec.Command("tmux", "display-message", "-p", "-t", name+":", "#{pane_id}").Output()
	s, err := NewTmux(t.TempDir(), t.TempDir(), strings.TrimSpace(string(orig)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	geom := func(pane string) (left, top, height int) {
		out, _ := exec.Command("tmux", "display-message", "-p", "-t", pane, "#{pane_left} #{pane_top} #{pane_height}").Output()
		fmt.Sscan(string(out), &left, &top, &height)
		return
	}
	ol, ot, oh := geom(strings.TrimSpace(string(orig)))
	nl, nt, nh := geom(s.Pane)
	if nl != ol || nt <= ot {
		t.Fatalf("shell pane at left=%d top=%d; rollator's at left=%d top=%d: want it below", nl, nt, ol, ot)
	}
	if nh >= oh {
		t.Errorf("shell pane height %d >= rollator's %d: the steps should keep most of the window", nh, oh)
	}
}

// tmuxSession makes a Tmux session in a fresh detached tmux session.
func tmuxSession(t *testing.T) *Tmux {
	t.Helper()
	mk, ok := backends(t)["tmux"]
	if !ok {
		t.Skip("no tmux")
	}
	s := mk(t, t.TempDir()).(*Tmux)
	t.Cleanup(func() { s.Close() })
	return s
}

func screen(t *testing.T, s *Tmux) string {
	t.Helper()
	out, _ := exec.Command("tmux", "capture-pane", "-p", "-J", "-S", "-", "-t", s.Pane).Output()
	return string(out)
}

// In the pane, a block looks as if it had been pasted at the prompt: the
// command after "$ ", then its output. No rollator plumbing.
func TestTmuxTranscriptLooksTyped(t *testing.T) {
	s := tmuxSession(t)
	r := run(t, s, "echo hi\necho err >&2")
	if r.Stdout() != "hi\n" || r.Stderr() != "err\n" {
		t.Fatalf("captured stdout=%q stderr=%q", r.Stdout(), r.Stderr())
	}
	time.Sleep(200 * time.Millisecond)
	sc := screen(t, s)
	if !strings.Contains(sc, "$ echo hi\necho err >&2\n") {
		t.Errorf("command not shown as typed:\n%s", sc)
	}
	for _, line := range []string{"\nhi\n", "\nerr\n"} {
		if !strings.Contains(sc, line) {
			t.Errorf("output %q missing:\n%s", line, sc)
		}
	}
	for _, noise := range []string{"── block", "── output", "── exit", "__rp", "__rx", "source "} {
		if strings.Contains(sc, noise) {
			t.Errorf("pane shows %q:\n%s", noise, sc)
		}
	}
}

// Output reaches the pane while the block runs, as it would by hand.
func TestTmuxOutputIsLive(t *testing.T) {
	s := tmuxSession(t)
	done := make(chan Result)
	go func() { done <- run(t, s, "echo first\nsleep 2\necho second") }()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for !strings.Contains(screen(t, s), "\nfirst\n") {
		if time.Now().After(deadline) {
			t.Fatalf("no live output:\n%s", screen(t, s))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if r := <-done; r.Stdout() != "first\nsecond\n" {
		t.Fatalf("stdout = %q", r.Stdout())
	}
}

var timingRe = regexp.MustCompile(`\d\d:\d\d:\d\d → \d\d:\d\d:\d\d · (\d+ms|\d+\.\ds|\d+m\d\ds)`)

// lastPromptInfo is the first line of the pane's latest prompt.
func lastPromptInfo(t *testing.T, s *Tmux) string {
	t.Helper()
	time.Sleep(200 * time.Millisecond)
	lines := strings.Split(strings.TrimRight(screen(t, s), "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "rollator ") {
			return lines[i]
		}
	}
	t.Fatalf("no prompt on screen:\n%s", screen(t, s))
	return ""
}

// The prompt shows when the last command ran, how long it took, and its
// exit status when it failed; rollator's own reads leave it alone; and it
// can be turned off.
func TestTmuxPromptShowsTiming(t *testing.T) {
	s := tmuxSession(t)
	if p := lastPromptInfo(t, s); timingRe.MatchString(p) {
		t.Fatalf("timing before any command: %q", p)
	}
	run(t, s, "sleep 0.3")
	p := lastPromptInfo(t, s)
	if !timingRe.MatchString(p) || strings.Contains(p, "exit") {
		t.Fatalf("after sleep: %q", p)
	}
	run(t, s, "false")
	failed := lastPromptInfo(t, s)
	if !strings.HasSuffix(failed, " · exit 1") {
		t.Fatalf("after false: %q", failed)
	}
	if _, err := s.Vars(context.Background(), []string{"HOME"}); err != nil {
		t.Fatal(err)
	}
	if p := lastPromptInfo(t, s); p != failed {
		t.Errorf("a quiet read changed the prompt: %q, was %q", p, failed)
	}
	if err := s.SetTimes(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if p := lastPromptInfo(t, s); timingRe.MatchString(p) {
		t.Errorf("timing shown after SetTimes(false): %q", p)
	}
	s.SetTimes(context.Background(), true)
	if p := lastPromptInfo(t, s); p != failed {
		t.Errorf("after SetTimes(true): %q, want %q", p, failed)
	}
}

// The tmux backend reports the timing the shell measured, the same numbers
// the prompt shows, not rollator's polling-inflated view.
func TestTmuxReportsShellTiming(t *testing.T) {
	s := tmuxSession(t)
	before := time.Now()
	r := run(t, s, "sleep 0.2")
	if r.Started.Before(before.Add(-time.Second)) || r.Started.After(time.Now()) {
		t.Errorf("started = %v", r.Started)
	}
	if r.Duration < 200*time.Millisecond || r.Duration > 290*time.Millisecond {
		t.Errorf("duration = %v, want just over 200ms", r.Duration)
	}
}

// The shell pane gets rollator's environment, as the pipe backend does,
// not the tmux server's: variables exported before launching rollator are
// there. The values never go on a command line, where ps would show them.
func TestTmuxPaneGetsRollatorsEnvironment(t *testing.T) {
	t.Setenv("ROLLATOR_TEST_VAR", "it's \"here\"\n$(not run) too")
	t.Setenv("ROLLATOR_TEST_EMPTY", "")
	s := tmuxSession(t)
	r := run(t, s, `printf '%s|' "$ROLLATOR_TEST_VAR" "${ROLLATOR_TEST_EMPTY-unset}" "$TMUX_PANE"`)
	want := "it's \"here\"\n$(not run) too||" + s.Pane + "|"
	if r.Stdout() != want {
		t.Errorf("pane saw %q, want %q", r.Stdout(), want)
	}
	if left, _ := filepath.Glob(filepath.Join(s.scratch, "*env*")); len(left) > 0 {
		t.Errorf("environment file left in scratch: %v", left)
	}
}

// A block that leaves a background job running doesn't make bash complain
// in the pane when the next block runs.
func TestTmuxBackgroundJobThenNextBlock(t *testing.T) {
	s := tmuxSession(t)
	run(t, s, "[ -n \"${BG-}\" ] && { kill \"$BG\" 2>/dev/null; wait \"$BG\" 2>/dev/null; }\nexport W=$(mktemp -d)\nbash -c 'sleep 2; :' \"$W/bg\" >/dev/null 2>&1 &\nBG=$!")
	for i := range 3 {
		if r := run(t, s, "echo one"); r.Stdout() != "one\n" {
			t.Fatalf("run %d: stdout %q", i, r.Stdout())
		}
	}
	if sc := screen(t, s); strings.Contains(sc, "bash:") {
		t.Errorf("bash complained in the pane:\n%s", sc)
	}
	run(t, s, `kill "$BG"`)
}
