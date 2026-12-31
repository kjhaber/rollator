// Command rollator runs Markdown demos, step by step or all at once.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
	"github.com/kjhaber/rollator/internal/state"
	"github.com/kjhaber/rollator/internal/tui"
)

// version is stamped by a release build (`-X main.version=…`). Local
// builds leave it as "dev" and the TUI reports the commit instead.
var version = "dev"

func init() { tui.SetReleaseVersion(version) }

const usage = `rollator: run Markdown demos.

Usage:
  rollator step [flags] DEMO.md|DIR   step through a demo, or choose one in a directory
  rollator run  [flags] DEMO.md       run every step without stopping (check the demo still does what it says)
  rollator list DEMO.md|DIR           show a demo's steps, or the demos in a directory
  rollator cleanup DEMO.md            run the cleanup of earlier runs that stopped before it
  rollator exec --step REF DEMO.md    print a step's commands to eval in this shell
  rollator browser ACTION ...         drive a browser tab from a demo's commands (rollator browser help)
  rollator completion SHELL           print a completion script (bash, zsh or fish)
  rollator --version                  print the version
  rollator DEMO.md|DIR                step on a terminal; run a file when CI is set or output isn't a terminal

Flags:
`

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	out, progress := outputFor(os.Stdout, isTerminal(os.Stdout), os.Getenv("NO_COLOR"))
	tty = progress
	os.Exit(run(os.Args[1:], out, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version") {
		fmt.Fprintf(stdout, "rollator %s\n", tui.Version())
		return 0
	}
	if len(args) > 0 && args[0] == "browser" {
		return browserCommand(args[1:], stdout, stderr)
	}
	mode := ""
	if len(args) > 0 {
		switch args[0] {
		case "step", "run", "list", "cleanup":
			mode, args = args[0], args[1:]
		case "exec":
			return execCommand(args[1:], stdout, stderr)
		case "completion":
			return completionCommand(args[1:], stdout, stderr)
		case "__complete-steps":
			return completeSteps(args[1:], stdout, stderr)
		}
	}

	fs := flag.NewFlagSet("rollator", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		dir      = fs.String("C", "", "run commands from `dir` (default: the current directory)")
		strict   = fs.Bool("strict", false, "fail the run if any step is unchecked or manual")
		timeout  = fs.Duration("timeout", 0, "timeout for blocks that don't set {timeout=} (default: the demo's, else 15s)")
		jsonOut  = fs.String("report-json", "", "write a JSON report to `file`")
		junitOut = fs.String("report-junit", "", "write a JUnit XML report to `file`")
		mdOut    = fs.String("report-md", "", "write a short Markdown report to `file`, to paste into a coding agent's prompt")
		noTmux   = fs.Bool("no-tmux", false, "step: run the shell hidden, even inside tmux")
		noTimes  = fs.Bool("no-times", false, "step: start with block timestamps hidden (t toggles them)")
		update   = fs.Bool("update", false, "run: rewrite the expect blocks that failed with the actual output (like u in the stepper)")
		includes stringList
	)
	fs.Var(&includes, "include", "run step `id` despite excludeFromRunAll (repeatable)")
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	path := fs.Arg(0)
	fi, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	if fi.IsDir() {
		if len(includes) > 0 || *jsonOut != "" || *junitOut != "" || *mdOut != "" {
			fmt.Fprintln(stderr, "rollator: --include, --report-json, --report-junit and --report-md apply to one demo file, not a directory")
			return 2
		}
		return runDir(mode, path, dirConfig{workdir: *dir, strict: *strict, timeout: *timeout, noTmux: *noTmux, noTimes: *noTimes}, stdout, stderr)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	p, err := plan.Parse(path, src)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}

	if mode == "" {
		mode = "step"
		if os.Getenv("CI") != "" || !isTerminal(os.Stdout) {
			mode = "run"
		}
	}
	if mode == "list" {
		list(p, stdout)
		return 0
	}
	for _, ref := range includes {
		if p.Find(ref) == nil {
			fmt.Fprintf(stderr, "rollator: no step matches --include %q (rollator list %s shows the ids)\n", ref, path)
			return 2
		}
	}
	opts := runner.Options{Strict: *strict, Include: includes, Timeout: *timeout}
	abs, _ := filepath.Abs(path)
	store := &state.Store{Dir: state.DefaultDir()}
	if mode == "cleanup" {
		return cleanupCommand(store, p, abs, path, opts, stdout, stderr)
	}

	// step starts its bridge in stepFile, as a directory menu does for
	// each demo it opens.
	if p.Meta.Browser && mode == "run" {
		stop, err := runBridge(p)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		defer stop()
	}

	workdir := *dir
	if workdir == "" {
		workdir, _ = os.Getwd()
	}
	ctx, signalled, stopWatching := watchSignals(stderr)
	defer stopWatching()
	var rep *runner.Report

	if mode == "step" {
		var err error
		rep, err = stepFile(ctx, p, path, opts, workdir, *noTmux, !*noTimes, false, store, nil, stdout, stderr)
		if err != nil && ctx.Err() == nil {
			return 2
		}
	} else {
		orphans(store, p, abs, path, mode, opts, stdout, stderr)
		scratch, err := os.MkdirTemp("", "rollator-")
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		defer os.RemoveAll(scratch)

		// While a demo with cleanup runs, a record of it lets a later rollator
		// clean up if this one is killed before it can.
		var rec *state.Run
		if hasCleanup(p) {
			if rec, err = store.Begin(abs, workdir, scratch); err != nil {
				fmt.Fprintln(stderr, "rollator: can't record the run (cleanup after a crash won't be offered):", err)
				rec = nil
			}
		}
		sess, err := shell.NewPipe(workdir, scratch)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		r := runner.New(p, sess)
		attachSessions(r, rec, workdir, scratch, "")
		record(r, rec, workdir, scratch)
		defer closeSessions(r, stderr)
		rep = runAll(ctx, r, opts, stdout)
		finish(r, rec, path, stderr)
		if *update {
			ids, err := r.UpdateExpects()
			switch {
			case err != nil:
				fmt.Fprintln(stderr, "rollator: --update:", err)
			case len(ids) == 0:
				fmt.Fprintln(stdout, "--update: no failing expect blocks to update")
			default:
				fmt.Fprintf(stdout, "--update: updated the expect blocks of step(s) %s in %s; run again to check\n", strings.Join(ids, ", "), path)
			}
		}
	}

	if *jsonOut != "" {
		if err := os.WriteFile(*jsonOut, rep.JSON(), 0o644); err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
		}
	}
	if *junitOut != "" {
		if err := os.WriteFile(*junitOut, rep.JUnit(), 0o644); err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
		}
	}
	if *mdOut != "" {
		if err := os.WriteFile(*mdOut, rep.Markdown(), 0o644); err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
		}
	}
	if code := signalled(); code != 0 {
		return code
	}
	if !rep.OK() {
		return 1
	}
	return 0
}

func list(p *plan.Plan, w io.Writer) {
	fmt.Fprintf(w, "%s (%s)\n", p.Title, filepath.Base(p.Path))
	for _, s := range p.Steps {
		kind := "manual"
		if s.Automated() {
			checks := 0
			for _, b := range s.Blocks {
				if b.Expect != nil {
					checks++
				}
				checks += len(b.Asserts)
			}
			kind = fmt.Sprintf("%d block(s), %d check(s)", len(s.Blocks), checks)
		}
		extra := ""
		if s.ExcludeFromRunAll {
			extra = "  [excludeFromRunAll]"
		}
		fmt.Fprintf(w, "  %-28s %-40s %s%s\n", s.ID, trunc(s.Title, 40), kind, extra)
	}
}

func runAll(ctx context.Context, r *runner.Runner, o runner.Options, w io.Writer) *runner.Report {
	var (
		mu      sync.Mutex
		title   string
		started time.Time
		limit   time.Duration
	)
	if tty {
		r.OnStepStart = func(st *plan.Step) {
			mu.Lock()
			defer mu.Unlock()
			title, started, limit = st.Title, time.Now(), 0
			fmt.Fprint(w, progressLine(title, 0, 0))
		}
		r.OnBlockStart = func(st *plan.Step, i int, timeout time.Duration) {
			mu.Lock()
			defer mu.Unlock()
			started, limit = time.Now(), timeout
		}
		// The line counts down as a block nears its timeout.
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		go func() {
			for range tick.C {
				mu.Lock()
				if title != "" {
					fmt.Fprint(w, "\r\033[K"+progressLine(title, limit, time.Since(started)))
				}
				mu.Unlock()
			}
		}()
	}
	r.OnStepDone = func(res *runner.StepResult) {
		mu.Lock()
		defer mu.Unlock()
		if tty {
			fmt.Fprint(w, "\r\033[K")
		}
		title = ""
		printStep(w, res)
	}
	rep := r.RunAll(ctx, o)
	mu.Lock()
	title = ""
	mu.Unlock()
	printSummary(rep, w)
	return rep
}

var icons = map[runner.Status]string{
	runner.Passed: "\033[32m✓\033[0m", runner.Failed: "\033[31m✗\033[0m", runner.Errored: "\033[31m!\033[0m",
	runner.Skipped: "\033[2m-\033[0m", runner.Unchecked: "\033[33m?\033[0m", runner.Manual: "\033[33m☐\033[0m",
}

func printStep(w io.Writer, res *runner.StepResult) {
	note := ""
	switch res.Status {
	case runner.Unchecked:
		note = " \033[2m(no checks; exit 0)\033[0m"
	case runner.Manual:
		note = " \033[2m(manual)\033[0m"
	case runner.Skipped:
		note = " \033[2m(" + res.Error + ")\033[0m"
	}
	fmt.Fprintf(w, "  %s  %s%s \033[2m%.1fs\033[0m\n", icons[res.Status], res.Title, note, float64(res.DurationMS)/1000)
	if res.Status != runner.Failed && res.Status != runner.Errored {
		return
	}
	for _, b := range res.Blocks {
		if b.Error != "" {
			fmt.Fprintf(w, "       block at line %d: %s\n", b.Line, b.Error)
		}
		for _, c := range b.Checks {
			if !c.Pass {
				fmt.Fprintf(w, "       \033[31m%s\033[0m (block at line %d)\n", c.Check, b.Line)
				for _, l := range strings.Split(strings.TrimRight(c.Message, "\n"), "\n") {
					fmt.Fprintf(w, "         %s\n", l)
				}
			}
		}
		if b.Error != "" || failed(b) {
			if s := strings.TrimSpace(b.Stderr); s != "" {
				fmt.Fprintf(w, "       stderr: %s\n", trunc(strings.ReplaceAll(s, "\n", " ⏎ "), 300))
			}
		}
		if b.Guidance != "" {
			for i, l := range strings.Split(b.Guidance, "\n") {
				lead := "       if it fails: "
				if i > 0 {
					lead = strings.Repeat(" ", len(lead))
				}
				fmt.Fprintln(w, strings.TrimRight(lead+l, " "))
			}
		}
	}
}

func failed(b *runner.BlockResult) bool {
	for _, c := range b.Checks {
		if !c.Pass {
			return true
		}
	}
	return false
}

func printSummary(rep *runner.Report, w io.Writer) {
	var parts []string
	for _, s := range []runner.Status{runner.Passed, runner.Failed, runner.Errored, runner.Unchecked, runner.Manual, runner.Skipped, runner.Pending} {
		if n := rep.Summary[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, s))
		}
	}
	verdict := "\033[32mOK\033[0m"
	if !rep.OK() {
		verdict = "\033[31mFAIL\033[0m"
	}
	fmt.Fprintf(w, "\n%s  %s  (%.1fs)\n", verdict, strings.Join(parts, ", "), float64(rep.DurationMS)/1000)
}

func trunc(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// tty is whether stdout is a terminal, which gets a live progress line.
var tty bool

// outputFor is run's stdout: on a terminal, as is, or with NO_COLOR set
// only its colour codes stripped (the progress line still redraws); off a
// terminal, every escape stripped. It also says whether to draw progress.
func outputFor(w io.Writer, terminal bool, noColor string) (io.Writer, bool) {
	switch {
	case !terminal:
		return plainWriter{w, ansiRe}, false
	case noColor != "":
		return plainWriter{w, sgrRe}, true
	}
	return w, true
}

var sgrRe = regexp.MustCompile("\033\\[[0-9;]*m")

var ansiRe = regexp.MustCompile("\033\\[[0-9;]*[A-Za-z]")

// plainWriter strips the escapes re matches.
type plainWriter struct {
	w  io.Writer
	re *regexp.Regexp
}

func (p plainWriter) Write(b []byte) (int, error) {
	if _, err := p.w.Write(p.re.ReplaceAll(b, nil)); err != nil {
		return 0, err
	}
	return len(b), nil
}

// progressLine is run's line for the step in progress, with a countdown
// once its block nears its timeout.
func progressLine(title string, timeout, elapsed time.Duration) string {
	s := "  …  " + title
	if left, show := runner.Countdown(timeout, elapsed); show && timeout > 0 {
		s += fmt.Sprintf(" · times out in %ds", int((left+time.Second-1)/time.Second))
	}
	return s
}
