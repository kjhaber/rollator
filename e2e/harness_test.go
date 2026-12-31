// Package e2e drives the built rollator binary the way a person does: in a
// real terminal (a private tmux server), with real keys, reading both the
// stepper and the shell pane, and afterwards checking that nothing was left
// behind on the machine.
package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var (
	bin      string // the rollator binary under test
	repoRoot string
	servers  atomic.Int64
)

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("tmux"); err != nil || os.Getenv("ROLLATOR_SKIP_TMUX") != "" {
		fmt.Println("e2e: skipped (needs tmux)")
		os.Exit(0)
	}
	root, err := filepath.Abs("..")
	if err != nil {
		panic(err)
	}
	repoRoot = root
	dir, err := os.MkdirTemp("", "rollator-e2e-bin-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "rollator")
	build := exec.Command("go", "build", "-o", bin, "./cmd/rollator")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Printf("e2e: build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// The tmux config for the private server. remain-on-exit keeps rollator's
// pane (and its exit status) after it quits; extended-keys lets shift+enter
// through, as in a terminal set up for the kitty keyboard protocol.
const tmuxConf = `set -g remain-on-exit on
set -s extended-keys on
set -s extended-keys-format csi-u
set -g history-limit 10000
set -g status off
`

// term is one test's private tmux server. Window "keep" holds it open;
// rollator runs in windows of its own, so a test can close one the way a
// person closes a terminal window.
type term struct {
	t        *testing.T
	sock     string // tmux -L socket name
	conf     string
	tmp      string   // TMPDIR for rollator and the plan: must end empty
	state    string   // ROLLATOR_STATE_DIR: must end with no run records
	ui       string   // the current rollator's pane
	planPath string   // the plan start ran
	shell    string   // the shell pane it opened below, if any
	env      []string // more NAME=value for rollator, from the test
}

// newTerm starts the private tmux server.
func newTerm(t *testing.T) *term {
	t.Helper()
	base := t.TempDir()
	x := &term{
		t:     t,
		sock:  fmt.Sprintf("rollator-e2e-%d-%d", os.Getpid(), servers.Add(1)),
		conf:  filepath.Join(base, "tmux.conf"),
		tmp:   filepath.Join(base, "tmp"),
		state: filepath.Join(base, "state"),
	}
	if err := os.WriteFile(x.conf, []byte(tmuxConf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(x.tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.tmux("kill-server") })
	if out, err := x.tmux("new-session", "-d", "-s", "e2e", "-n", "keep", "-x", "150", "-y", "45", "--", "cat"); err != nil {
		t.Fatalf("tmux new-session: %v: %s", err, out)
	}
	return x
}

// launch runs `rollator args...` in a new window, from the repository,
// and makes it the current rollator. It doesn't wait for anything.
func (x *term) launch(args ...string) {
	x.t.Helper()
	cmd := []string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-c", repoRoot,
		"-e", "TMPDIR=" + x.tmp, "-e", "ROLLATOR_STATE_DIR=" + x.state}
	for _, kv := range x.env {
		cmd = append(cmd, "-e", kv)
	}
	cmd = append(append(cmd, "--", bin), args...)
	x.ui, x.shell = strings.TrimSpace(x.must(cmd...)), ""
}

// findShell waits for the current rollator's shell pane.
func (x *term) findShell() {
	x.t.Helper()
	x.waitFor("the shell pane", func() bool {
		out, _ := x.tmux("list-panes", "-t", x.ui, "-F", "#{pane_id}")
		for _, p := range strings.Fields(out) {
			if p != x.ui {
				x.shell = p
			}
		}
		return x.shell != ""
	})
}

// start runs `rollator step <plan> args...` and waits for the stepper and
// its shell pane to be up.
func start(t *testing.T, plan string, args ...string) *term {
	t.Helper()
	x := newTerm(t)
	x.planPath = plan
	x.launch(append([]string{"step", plan}, args...)...)
	x.findShell()
	x.waitUI("?: help") // the start footer, on a step or on the introduction
	return x
}

// pid is the current rollator's process id.
func (x *term) pid() int {
	x.t.Helper()
	var pid int
	fmt.Sscan(x.must("display", "-p", "-t", x.ui, "#{pane_pid}"), &pid)
	return pid
}

// signal sends sig to the current rollator.
func (x *term) signal(sig syscall.Signal) {
	x.t.Helper()
	if err := syscall.Kill(x.pid(), sig); err != nil {
		x.t.Fatal(err)
	}
}

// gone waits for a process to end.
func (x *term) gone(pid int) {
	x.t.Helper()
	x.waitFor(fmt.Sprintf("process %d to end", pid), func() bool { return syscall.Kill(pid, 0) != nil })
}

func (x *term) tmux(args ...string) (string, error) {
	out, err := exec.Command("tmux", append([]string{"-L", x.sock, "-f", x.conf}, args...)...).CombinedOutput()
	return string(out), err
}

func (x *term) must(args ...string) string {
	x.t.Helper()
	out, err := x.tmux(args...)
	if err != nil {
		x.t.Fatalf("tmux %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return out
}

// keys sends tmux key names (Enter, S-Enter, C-c, q, ...) to the stepper.
func (x *term) keys(keys ...string) {
	x.t.Helper()
	for _, k := range keys {
		x.must("send-keys", "-t", x.ui, k)
		time.Sleep(50 * time.Millisecond) // a person's pace; also keeps keys distinct
	}
}

// UI is the stepper's screen.
func (x *term) UI() string { return x.capture(x.ui, false) }

// Shell is the shell pane, scrollback included, with wrapped lines joined.
func (x *term) Shell() string {
	if x.shell == "" {
		return ""
	}
	return x.capture(x.shell, true)
}

func (x *term) capture(pane string, history bool) string {
	args := []string{"capture-pane", "-p", "-t", pane}
	if history {
		args = append(args, "-J", "-S", "-")
	}
	out, _ := x.tmux(args...)
	return out
}

// selected is the title the stepper's detail pane shows: the selected step.
func (x *term) selected() string {
	first, _, _ := strings.Cut(x.UI(), "\n")
	_, right, ok := strings.Cut(first, "│")
	if !ok {
		return ""
	}
	// The title, then two spaces and the status: "1. One  ✓ passed".
	title, _, _ := strings.Cut(strings.TrimSpace(right), "  ")
	return strings.TrimSpace(title)
}

func (x *term) waitUI(text string) {
	x.t.Helper()
	x.waitFor(fmt.Sprintf("%q in the stepper", text), func() bool { return strings.Contains(x.UI(), text) })
}

func (x *term) waitUIRe(re *regexp.Regexp) {
	x.t.Helper()
	x.waitFor(fmt.Sprintf("/%s/ in the stepper", re), func() bool { return re.MatchString(x.UI()) })
}

func (x *term) waitShellRe(re *regexp.Regexp) {
	x.t.Helper()
	x.waitFor(fmt.Sprintf("/%s/ in the shell pane", re), func() bool { return re.MatchString(x.Shell()) })
}

func (x *term) waitSelected(title string) {
	x.t.Helper()
	x.waitFor(fmt.Sprintf("%q selected", title), func() bool { return x.selected() == title })
}

// waitFor polls ok for up to 15 seconds, then fails showing both panes.
func (x *term) waitFor(what string, ok func() bool) {
	x.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	x.t.Fatalf("timed out waiting for %s\n── stepper:\n%s\n── shell pane:\n%s", what, x.UI(), tail(x.Shell(), 40))
}

// exited waits for rollator to quit and returns its exit status.
func (x *term) exited() int {
	x.t.Helper()
	var status int
	x.waitFor("rollator to exit", func() bool {
		out, _ := x.tmux("display", "-p", "-t", x.ui, "#{pane_dead} #{pane_dead_status}")
		dead, st, _ := strings.Cut(strings.TrimSpace(out), " ")
		if dead != "1" {
			return false
		}
		fmt.Sscan(st, &status)
		return true
	})
	return status
}

// quit quits with q, answering the cleanup prompt, and returns the exit status.
func (x *term) quit(runCleanup bool) int {
	x.t.Helper()
	x.noShellErrors()
	x.keys("q")
	x.waitUI("Run cleanup before quitting?")
	if runCleanup {
		x.keys("y")
	} else {
		x.keys("n")
	}
	return x.exited()
}

// noLeftovers checks, after rollator has quit, that its shell pane is gone,
// its TMPDIR is empty (rollator's scratch files and anything the plan made
// with mktemp), and no process mentions that TMPDIR. Leftover processes are
// killed so one failure doesn't leak into other tests.
func (x *term) noLeftovers() {
	x.t.Helper()
	if x.ui != "" {
		if out, err := x.tmux("list-panes", "-t", x.ui, "-F", "#{pane_id}"); err == nil {
			for _, p := range strings.Fields(out) {
				if p != x.ui {
					x.t.Errorf("pane %s still open", p)
				}
			}
		}
	}
	if runs, _ := os.ReadDir(filepath.Join(x.state, "runs")); len(runs) > 0 {
		x.t.Errorf("run records left: %v", runs)
	}
	// Give processes a moment to finish dying after a kill.
	var procs string
	for i := 0; i < 20; i++ {
		procs = x.procs()
		if procs == "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if procs != "" {
		x.t.Errorf("processes left running:\n%s", procs)
		for _, line := range strings.Split(procs, "\n") {
			pid, _, _ := strings.Cut(line, " ")
			exec.Command("kill", pid).Run()
		}
	}
	entries, _ := os.ReadDir(x.tmp)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) > 0 {
		x.t.Errorf("left behind in TMPDIR: %v", names)
	}
}

// plan writes a plan file for the test and returns its path.
func plan(t *testing.T, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func tail(s string, lines int) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(ls) > lines {
		ls = ls[len(ls)-lines:]
	}
	return strings.Join(ls, "\n")
}

func needs(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("needs %s", tool)
		}
	}
}

func leftNames(x *term) []string {
	entries, _ := os.ReadDir(x.tmp)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func clearTmp(x *term) {
	for _, n := range leftNames(x) {
		os.RemoveAll(filepath.Join(x.tmp, n))
	}
}

// procs lists processes whose command line mentions the test's TMPDIR,
// leaving out the test's own tmux server (started with it in its
// environment flags).
func (x *term) procs() string {
	out, _ := exec.Command("pgrep", "-fl", regexp.QuoteMeta(x.tmp)).Output()
	var keep []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" && !strings.Contains(line, x.sock) {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

// noShellErrors checks bash didn't complain in the shell pane. The test
// plans never cause bash errors, so any is rollator's plumbing showing
// (once seen: "bash: child setpgid (…): Operation not permitted").
func (x *term) noShellErrors() {
	x.t.Helper()
	for _, line := range strings.Split(x.Shell(), "\n") {
		if strings.Contains(line, "bash: ") {
			x.t.Errorf("bash complained in the shell pane: %q\n%s", line, tail(x.Shell(), 30))
			return
		}
	}
}

// waitShellless waits for text in the current rollator's pane, for runs
// with no shell pane (rollator run, rollator cleanup).
func (x *term) waitShellless(text string) { x.t.Helper(); x.waitUI(text) }
