package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
	"github.com/kjhaber/rollator/internal/state"
)

// stopSignals are the ways a run gets stopped from outside: Ctrl-C (or
// kill -INT), kill, and the terminal going away.
var stopSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}

// watchSignals returns a context that ends at the first stop signal, so
// the run interrupts its block and cleans up. A second signal exits at
// once, leaving the run record for `rollator cleanup`. exitCode is
// 128+signal once one has come, else 0.
func watchSignals(stderr io.Writer) (ctx context.Context, exitCode func() int, stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, stopSignals...)
	var got atomic.Int32
	go func() {
		s, ok := <-ch
		if !ok {
			return
		}
		got.Store(int32(s.(syscall.Signal)))
		cancel()
		if s, ok = <-ch; ok {
			fmt.Fprintln(stderr, "rollator: stopping now, without cleanup (rollator cleanup runs it later)")
			os.Exit(128 + int(s.(syscall.Signal)))
		}
	}()
	exitCode = func() int {
		if n := got.Load(); n != 0 {
			return 128 + int(n)
		}
		return 0
	}
	return ctx, exitCode, func() { signal.Stop(ch); close(ch); cancel() }
}

func hasCleanup(p *plan.Plan) bool {
	for _, s := range p.Steps {
		if s.Kind == plan.KindCleanup && s.Automated() {
			return true
		}
	}
	return false
}

// anyRan reports whether any step ran, or was given a verdict.
func anyRan(r *runner.Runner) bool {
	for _, res := range r.Results {
		if res.Status != runner.Pending {
			return true
		}
	}
	return false
}

func pendingCleanup(r *runner.Runner) bool {
	for _, s := range r.Plan.Steps {
		if s.Kind == plan.KindCleanup && s.Automated() && r.Results[s.ID].Status == runner.Pending {
			return true
		}
	}
	return false
}

// record ties a runner to its run record: each session's snapshot is saved
// after every step, and a dead or busy session is revived from its own
// snapshot for cleanup.
func record(r *runner.Runner, rec *state.Run, workdir, scratch string) {
	if rec == nil {
		return
	}
	if t, ok := r.Shell.(*shell.Tmux); ok {
		rec.SetPane(t.Pane, os.Getenv("TMUX"))
	}
	r.Checkpoint = func(ctx context.Context) {
		r.EachSession(func(name string, s shell.Session) {
			if len(s.Running()) > 0 {
				return // a busy session keeps the snapshot it already has
			}
			if snap, err := s.Snapshot(ctx, r.Plan.Meta.Redact); err == nil {
				rec.SaveSnapshot(name, snap)
			}
		})
		savePanes(r, rec)
	}
	r.Revive = func(ctx context.Context) (shell.Session, error) {
		return revive(ctx, workdir, scratch, rec.SessionPath())
	}
	r.ReviveSession = func(ctx context.Context, name string) (shell.Session, error) {
		return revive(ctx, workdir, scratch, rec.SnapshotPath(name))
	}
}

// attachSessions starts a named session on first use: a pane beside the
// default one inside tmux (pane is that pane's id), or a pipe shell
// otherwise. pane is empty outside tmux.
func attachSessions(r *runner.Runner, rec *state.Run, workdir, scratch, pane string) {
	if pane != "" && rec != nil {
		rec.SetPanes([]state.Pane{{ID: pane}}, os.Getenv("TMUX"))
	}
	last := pane
	r.OpenSession = func(name string) (shell.Session, error) {
		dir := filepath.Join(scratch, "sessions", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		if pane == "" {
			return shell.NewPipe(workdir, dir)
		}
		target := last
		if target == "" {
			target = pane
		}
		t, err := shell.NewTmuxBeside(workdir, dir, target, name)
		if err != nil {
			return nil, err
		}
		last = t.Pane
		if rec != nil {
			panes := append(append([]state.Pane{}, rec.Info.Panes...), state.Pane{Name: name, ID: t.Pane})
			rec.SetPanes(panes, os.Getenv("TMUX"))
		}
		return t, nil
	}
}

// savePanes writes the panes of the sessions still open.
func savePanes(r *runner.Runner, rec *state.Run) {
	if rec == nil {
		return
	}
	var panes []state.Pane
	r.EachSession(func(name string, s shell.Session) {
		if t, ok := s.(*shell.Tmux); ok && t.Pane != "" {
			panes = append(panes, state.Pane{Name: name, ID: t.Pane})
		}
	})
	if len(panes) > 0 {
		rec.SetPanes(panes, os.Getenv("TMUX"))
	}
}

// revive starts a hidden shell in workdir with a run's saved variables,
// functions and working directory.
func revive(ctx context.Context, workdir, scratch, snapshot string) (shell.Session, error) {
	dir, err := os.MkdirTemp(scratch, "revived-")
	if err != nil {
		return nil, err
	}
	s, err := shell.NewPipe(workdir, dir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(snapshot); err == nil {
		if err := shell.Restore(ctx, s, snapshot); err != nil {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

// finish removes the run record once there's nothing left to clean up,
// or says how to finish later. It reports whether the record is gone.
func finish(r *runner.Runner, rec *state.Run, path string, stderr io.Writer) {
	if rec == nil {
		return
	}
	cleanupErrored := false
	for _, s := range r.Plan.Steps {
		if s.Kind == plan.KindCleanup && r.Results[s.ID].Status == runner.Errored {
			cleanupErrored = true
		}
	}
	if (pendingCleanup(r) && anyRan(r)) || cleanupErrored {
		fmt.Fprintf(stderr, "rollator: cleanup didn't run; `rollator cleanup %s` runs it later\n", path)
		return
	}
	rec.Done()
}

// orphans deals with earlier runs of the demo that stopped before their
// cleanup. On a terminal, step asks whether to run each one's cleanup now;
// otherwise rollator says how.
func orphans(store *state.Store, p *plan.Plan, abs, path, mode string, opts runner.Options, stdout, stderr io.Writer) {
	runs, err := store.Orphans(abs)
	if err != nil || len(runs) == 0 {
		return
	}
	if mode != "step" || !isTerminal(os.Stdin) {
		fmt.Fprintf(stderr, "rollator: %d earlier run(s) of this demo stopped before cleanup; `rollator cleanup %s` runs it\n", len(runs), path)
		return
	}
	in := bufio.NewReader(os.Stdin)
	for _, o := range runs {
		fmt.Fprintf(stdout, "A previous run of this demo (started %s, rollator pid %d) stopped before its cleanup.\nRun that cleanup now? [Y/n] ",
			o.Info.Started.Format("Jan 2 15:04:05"), o.Info.PID)
		answer, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "" && a != "y" && a != "yes" {
			fmt.Fprintf(stdout, "Left for later: `rollator cleanup %s` runs it.\n", path)
			continue
		}
		cleanupOrphan(p, o, opts, stdout)
	}
}

// cleanupCommand is `rollator cleanup DEMO`.
func cleanupCommand(store *state.Store, p *plan.Plan, abs, path string, opts runner.Options, stdout, stderr io.Writer) int {
	runs, err := store.Orphans(abs)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	if len(runs) == 0 {
		fmt.Fprintf(stdout, "No unfinished runs of %s.\n", path)
		return 0
	}
	code := 0
	for _, o := range runs {
		if !cleanupOrphan(p, o, opts, stdout) {
			code = 1
		}
	}
	return code
}

// cleanupOrphan runs a dead run's cleanup in a fresh shell restored from
// its snapshot, closes its shell pane if that's still open, removes its
// scratch directory and its record. It reports whether cleanup passed.
func cleanupOrphan(p *plan.Plan, o *state.Run, opts runner.Options, w io.Writer) bool {
	fmt.Fprintf(w, "Cleaning up after the run started %s (rollator pid %d)\n", o.Info.Started.Format("Jan 2 15:04:05"), o.Info.PID)
	scratch, err := os.MkdirTemp("", "rollator-")
	if err != nil {
		fmt.Fprintln(w, "rollator:", err)
		return false
	}
	defer os.RemoveAll(scratch)
	sess, err := revive(context.Background(), o.Info.Workdir, scratch, o.SessionPath())
	if err != nil {
		fmt.Fprintln(w, "rollator:", err)
		return false
	}
	r := runner.New(p, sess)
	r.OnStepDone = func(res *runner.StepResult) { printStep(w, res) }
	ok := true
	for _, res := range r.RunCleanup(context.Background(), opts) {
		ok = ok && res.Status == runner.Passed
	}
	sess.Close()
	closePanes(o.Info)
	removeScratch(o.Info.Scratch)
	o.Done()
	return ok
}

// closePanes closes a dead run's shell panes, default and named.
func closePanes(i state.Info) {
	if len(i.Panes) == 0 {
		closePane(i)
		return
	}
	seen := map[string]bool{}
	for _, p := range i.Panes {
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		closePane(state.Info{Pane: p.ID, TMUX: i.TMUX, Scratch: i.Scratch})
	}
	if i.Pane != "" && !seen[i.Pane] {
		closePane(i)
	}
}

// closePane closes a dead run's tmux shell pane, if it's still open and
// is still that run's (pane ids are reused when a tmux server restarts).
func closePane(i state.Info) {
	if i.Pane == "" || i.TMUX == "" || i.Scratch == "" {
		return
	}
	tmux := func(args ...string) *exec.Cmd {
		c := exec.Command("tmux", args...)
		c.Env = append(os.Environ(), "TMUX="+i.TMUX)
		return c
	}
	out, err := tmux("display-message", "-p", "-t", i.Pane, "#{pane_start_command}").Output()
	if err != nil || !strings.Contains(string(out), i.Scratch) {
		return
	}
	tmux("kill-pane", "-t", i.Pane).Run()
}

// removeScratch removes a dead run's scratch directory, if it is one.
func removeScratch(dir string) {
	if dir != "" && strings.HasPrefix(filepath.Base(dir), "rollator-") {
		os.RemoveAll(dir)
	}
}

// closeSessions closes every session. A command that ignored its stop
// signal may outlive that: rollator doesn't kill it unasked, so it says
// what is left and how to stop it.
func closeSessions(r *runner.Runner, stderr io.Writer) {
	if r == nil {
		return
	}
	for _, p := range r.CloseSessions() {
		if syscall.Kill(p.PID, 0) == nil {
			fmt.Fprintf(stderr, "rollator: process %d (%s) is still running; 'kill -9 %d' stops it\n", p.PID, p.Command, p.PID)
		}
	}
}
