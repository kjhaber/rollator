package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
	"github.com/kjhaber/rollator/internal/state"
	"github.com/kjhaber/rollator/internal/tui"
)

// dirConfig is the flags that apply when the argument is a directory.
// Reports, --update and --include stay with a single demo file: a directory
// is a menu (step) or a catalog (list), not one run.
type dirConfig struct {
	workdir string
	strict  bool
	timeout time.Duration
	noTmux  bool
	noTimes bool
}

// runDir handles a directory argument. step (and a bare invocation on a
// terminal) opens the menu. list prints the same catalog. run and cleanup
// need one demo file: running every demo would need a policy for failures,
// reports and --update that the menu does not have, and cleanup restores
// one demo's shell.
func runDir(mode, path string, cfg dirConfig, stdout, stderr io.Writer) int {
	switch mode {
	case "list":
		return listDir(path, stdout, stderr)
	case "run":
		fmt.Fprintf(stderr, "rollator: %s is a directory; `rollator run` needs one demo file. `rollator list %s` shows them, and `rollator step %s` chooses one.\n", path, path, path)
		return 2
	case "cleanup":
		fmt.Fprintf(stderr, "rollator: %s is a directory; `rollator cleanup` needs one demo file.\n", path)
		return 2
	case "", "step":
		if mode == "" && (os.Getenv("CI") != "" || !isTerminal(os.Stdout)) {
			fmt.Fprintf(stderr, "rollator: %s is a directory; name a demo file to run headless (`rollator list %s` shows them). On a terminal, `rollator step %s` chooses one.\n", path, path, path)
			return 2
		}
		return stepDir(path, cfg, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "rollator: %s is a directory\n", path)
		return 2
	}
}

func listDir(dir string, stdout, stderr io.Writer) int {
	files, err := plan.DemosIn(dir)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintf(stdout, "No markdown files in %s\n", dir)
		return 0
	}
	for _, f := range files {
		if f.Err != nil {
			fmt.Fprintf(stdout, "%s\n    %s\n", f.Name, f.Err)
			continue
		}
		title := f.Title
		if title == "" {
			title = "(no title)"
		}
		fmt.Fprintf(stdout, "%s    %s    %s\n", f.Name, title, f.StepsLabel())
	}
	return 0
}

// stepDir shows the menu and, for each demo the person opens, runs the
// stepper in a new shell. Quitting the stepper returns here; q on the
// menu exits. Exit status is 0: a failed step was already shown, and the
// person came back to the menu rather than ending a single run.
func stepDir(path string, cfg dirConfig, stdout, stderr io.Writer) int {
	ctx, signalled, stop := watchSignals(stderr)
	defer stop()
	var scratches []string
	defer func() {
		for _, s := range scratches {
			os.RemoveAll(s)
		}
	}()
	workdir := cfg.workdir
	if workdir == "" {
		workdir, _ = os.Getwd()
	}
	store := &state.Store{Dir: state.DefaultDir()}
	opts := runner.Options{Strict: cfg.strict, Timeout: cfg.timeout}
	outcomes := map[string]string{}
	sel := -1
	for {
		if ctx.Err() != nil {
			if code := signalled(); code != 0 {
				return code
			}
			return 0
		}
		files, err := plan.DemosIn(path)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		choice, err := tui.PickDemo(ctx, path, files, outcomes, sel)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		sel = choice.Sel
		if choice.Quit || choice.Path == "" || ctx.Err() != nil {
			if code := signalled(); code != 0 {
				return code
			}
			return 0
		}
		src, err := os.ReadFile(choice.Path)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		p, err := plan.Parse(choice.Path, src)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		rep, err := stepFile(ctx, p, choice.Path, opts, workdir, cfg.noTmux, !cfg.noTimes, true, store, &scratches, stdout, stderr)
		if code := signalled(); code != 0 {
			return code
		}
		if err != nil {
			return 2
		}
		if line := sessionOutcome(rep); line != "" {
			outcomes[choice.Path] = line
		}
	}
}

// stepFile runs one demo in the stepper. scratches, when set, keeps the
// scratch directory until the caller exits (a directory menu may still
// hold a run record that names it); otherwise the directory is removed
// when this demo ends. leaveToMenu skips the text summary: the menu shows
// the outcome instead.
func stepFile(ctx context.Context, p *plan.Plan, path string, opts runner.Options, workdir string, noTmux, times, leaveToMenu bool, store *state.Store, scratches *[]string, stdout, stderr io.Writer) (*runner.Report, error) {
	abs, _ := filepath.Abs(path)
	orphans(store, p, abs, path, "step", opts, stdout, stderr)
	if p.Meta.Browser {
		stop, err := runBridge(p)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return nil, err
		}
		defer stop()
	}
	scratch, err := os.MkdirTemp("", "rollator-")
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return nil, err
	}
	if scratches != nil {
		*scratches = append(*scratches, scratch)
	} else {
		defer os.RemoveAll(scratch)
	}

	// While a demo with cleanup runs, a record of it lets a later rollator
	// clean up if this one is killed before it can.
	var rec *state.Run
	if hasCleanup(p) {
		if rec, err = store.Begin(abs, workdir, scratch); err != nil {
			fmt.Fprintln(stderr, "rollator: can't record the run (cleanup after a crash won't be offered):", err)
			rec = nil
		}
	}

	var sess shell.Session
	pane := ""
	if os.Getenv("TMUX") != "" && !noTmux {
		t, err := shell.NewTmux(workdir, scratch, os.Getenv("TMUX_PANE"))
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return nil, err
		}
		sess, pane = t, t.Pane
	} else {
		pp, err := shell.NewPipe(workdir, scratch)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return nil, err
		}
		sess = pp
	}
	r := runner.New(p, sess)
	attachSessions(r, rec, workdir, scratch, pane)
	record(r, rec, workdir, scratch)
	defer closeSessions(r, stderr)
	start := time.Now()
	_, err = tui.Run(ctx, r, opts, times, leaveToMenu)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
	}
	// Stopped by a signal, or the stepper failed (a terminal that went
	// away): clean up here, in the shell pane if it's still there.
	if (err != nil || ctx.Err() != nil) && anyRan(r) && pendingCleanup(r) {
		fmt.Fprintln(stderr, "rollator: stopped; running cleanup")
		r.OnStepDone = func(res *runner.StepResult) { printStep(stderr, res) }
		r.RunCleanup(ctx, opts)
	}
	rep := r.Report(opts, start)
	if !leaveToMenu {
		printSummary(rep, stdout)
	}
	finish(r, rec, path, stderr)
	return rep, err
}
