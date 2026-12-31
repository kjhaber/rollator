package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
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
			name := fmt.Sprintf("rollator-test-%d-%s", os.Getpid(), strings.ReplaceAll(t.Name(), "/", "-"))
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

// {background=true} returns once the command is started. The session stays
// busy, and closing it stops that foreground command. A job a finished
// block started with & is left alone: the demo stops those itself.
func TestBackgroundBlockAndClose(t *testing.T) {
	dir := t.TempDir()
	s, err := NewPipe(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pidfile := filepath.Join(dir, "pid")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	_, err = s.RunBlock(ctx, "sleep 30 &\necho $! > "+q(pidfile)+"\nwait\n", BlockOpts{Background: true})
	if err != nil || time.Since(start) > time.Second {
		t.Fatalf("background returned %v after %s; want a quick start", err, time.Since(start).Round(time.Millisecond))
	}
	var pid int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(pidfile)
		if err == nil {
			fmt.Sscan(string(b), &pid)
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the background command never wrote its pid")
	}
	_, err = s.Run(context.Background(), "echo next\n")
	var busy *BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("second command: %v, want the session busy", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("process %d still running after the session closed", pid)
}

func TestCloseLeavesFinishedBlocksBackgroundJobs(t *testing.T) {
	dir := t.TempDir()
	s, err := NewPipe(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pidfile := filepath.Join(dir, "pid")
	run(t, s, "sleep 30 >/dev/null &\necho $! > "+q(pidfile)+"\n")
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	fmt.Sscan(string(b), &pid)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("process %d died when the session closed; a finished block's & job is the demo's to stop", pid)
	}
	syscall.Kill(pid, syscall.SIGKILL)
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

// A named session's pane sits beside the default shell pane, titled with
// the session name, and its prompt names it. Reading a variable there
// still doesn't print the value a second time.
func TestNamedSessionPaneOpensBeside(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	name := fmt.Sprintf("rollator-test-%d-beside", os.Getpid())
	if out, err := exec.Command("tmux", "new-session", "-d", "-s", name, "-x", "120", "-y", "40").CombinedOutput(); err != nil {
		t.Skipf("tmux: %v %s", err, out)
	}
	defer exec.Command("tmux", "kill-session", "-t", name).Run()
	orig, _ := exec.Command("tmux", "display-message", "-p", "-t", name+":", "#{pane_id}").Output()
	def, err := NewTmux(t.TempDir(), t.TempDir(), strings.TrimSpace(string(orig)))
	if err != nil {
		t.Fatal(err)
	}
	defer def.Close()
	s, err := NewTmuxBeside(t.TempDir(), t.TempDir(), def.Pane, "server")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	geom := func(pane string) (left, top int) {
		out, _ := exec.Command("tmux", "display-message", "-p", "-t", pane, "#{pane_left} #{pane_top}").Output()
		fmt.Sscan(string(out), &left, &top)
		return
	}
	dl, dt := geom(def.Pane)
	nl, nt := geom(s.Pane)
	if nt != dt || nl <= dl {
		t.Fatalf("named pane at left=%d top=%d; default shell at left=%d top=%d: want it beside", nl, nt, dl, dt)
	}
	title, _ := exec.Command("tmux", "display-message", "-p", "-t", s.Pane, "#{pane_title}").Output()
	if strings.TrimSpace(string(title)) != "server" {
		t.Errorf("pane title %q, want server", strings.TrimSpace(string(title)))
	}
	border, _ := exec.Command("tmux", "show-options", "-wv", "-t", s.Pane, "pane-border-status").Output()
	if strings.TrimSpace(string(border)) != "top" {
		t.Errorf("pane-border-status %q, want top", strings.TrimSpace(string(border)))
	}
	run(t, s, "SECRET=topsecret-value\n")
	if _, err := s.Vars(context.Background(), []string{"SECRET"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	screen, _ := exec.Command("tmux", "capture-pane", "-p", "-S", "-", "-t", s.Pane).Output()
	if strings.Count(string(screen), "topsecret-value") > 1 {
		t.Fatalf("secret shown in named pane:\n%s", screen)
	}
	if !strings.Contains(string(screen), "rollator:server") {
		t.Errorf("prompt doesn't name the session:\n%s", screen)
	}
}

// The shell pane opens below the pane rollator runs in, not beside it.
func TestTmuxPaneOpensBelow(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	name := fmt.Sprintf("rollator-test-%d-below", os.Getpid())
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

// A background block in the pane returns without waiting, and the pane
// keeps showing the command.
func TestTmuxBackgroundDoesNotWait(t *testing.T) {
	s := tmuxSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	_, err := s.RunBlock(ctx, "echo started\nsleep 30\n", BlockOpts{Background: true})
	if err != nil || time.Since(start) > time.Second {
		t.Fatalf("background returned %v after %s; want a quick start", err, time.Since(start).Round(time.Millisecond))
	}
	time.Sleep(300 * time.Millisecond)
	if !strings.Contains(screen(t, s), "started") {
		t.Fatalf("pane:\n%s", screen(t, s))
	}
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

// A snapshot of a session, restored into a fresh one, brings back what a
// cleanup step needs: variables (exported or not, arrays too), functions,
// the working directory. Variables to keep secret are left out, and
// nothing about it shows in the pane.
func TestSnapshotRestore(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			sub := filepath.Join(work, "sub")
			os.Mkdir(sub, 0o755)
			s := mk(t, work)
			defer s.Close()
			run(t, s, `export E="exported value"; P="it's \"quoted\""; A=(one "two words"); TOKEN=s3cret
greet() { echo "hello $1"; }
cd sub`)
			ctx := context.Background()
			snap, err := s.Snapshot(ctx, []string{"TOKEN"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(snap), "s3cret") {
				t.Fatalf("snapshot holds the redacted value:\n%s", snap)
			}
			if tm, ok := s.(*Tmux); ok {
				if sc := screen(t, tm); strings.Contains(sc, "declare") || strings.Contains(sc, "compgen") {
					t.Errorf("snapshot showed in the pane:\n%s", sc)
				}
			}

			fresh, err := NewPipe(work, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer fresh.Close()
			file := filepath.Join(t.TempDir(), "session.sh")
			os.WriteFile(file, snap, 0o600)
			if err := Restore(ctx, fresh, file); err != nil {
				t.Fatal(err)
			}
			r := run(t, fresh, `printf '%s|' "$E" "$P" "${A[1]}" "${TOKEN-unset}" "$(greet you)" "$PWD"; bash -c 'printf "%s|" "$E"'`)
			want := "exported value|it's \"quoted\"|two words|unset|hello you|" + realPath(t, sub) + "|exported value|"
			if r.Stdout() != want {
				t.Errorf("restored session gave\n%q\nwant\n%q\nstderr: %s", r.Stdout(), want, r.Stderr())
			}
		})
	}
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Alive tells whether the session's shell can still run blocks.
func TestAlive(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := mk(t, t.TempDir())
			if !s.Alive() {
				t.Fatal("new session not alive")
			}
			s.Close()
			deadline := time.Now().Add(3 * time.Second)
			for s.Alive() && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if s.Alive() {
				t.Error("still alive after Close")
			}
		})
	}
}

// The headless shell is in its own process group, so a Ctrl-C at the
// terminal (sent to the terminal's whole foreground group) reaches only
// rollator, which then interrupts the block itself: the session survives
// for cleanup.
func TestPipeShellHasItsOwnProcessGroup(t *testing.T) {
	p, err := NewPipe(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	r := run(t, p, `ps -o pgid= -p $$; ps -o pgid= -p $PPID`)
	f := strings.Fields(r.Stdout())
	if len(f) != 2 || f[0] == f[1] {
		t.Errorf("shell and rollator process groups: %q", r.Stdout())
	}
}

// Quiet reads erase their own line and redraw the prompt in place, even
// when the prompt wraps (a long working directory): no partial prompt is
// left behind.
func TestTmuxQuietReadsWithAWrappingPrompt(t *testing.T) {
	mk, ok := backends(t)["tmux"]
	if !ok {
		t.Skip("no tmux")
	}
	long := filepath.Join(t.TempDir(), strings.Repeat("a-rather-long-directory-name-", 5))
	if err := os.MkdirAll(long, 0o755); err != nil {
		t.Fatal(err)
	}
	s := mk(t, long).(*Tmux)
	defer s.Close()
	run(t, s, "echo hi")
	for range 3 {
		if _, err := s.Vars(context.Background(), []string{"HOME"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Snapshot(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
	}
	sc := screen(t, s)
	if n := strings.Count(sc, "\nrollator ") + boolInt(strings.HasPrefix(sc, "rollator ")); n != 2 {
		t.Errorf("%d prompt lines, want 2 (before and after echo hi):\n%s", n, sc)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
