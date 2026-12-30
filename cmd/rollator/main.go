// Command rollator runs Markdown testplans, step by step or all at once.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
	"github.com/kjhaber/rollator/internal/tui"
)

const usage = `rollator: run Markdown testplans.

Usage:
  rollator step [flags] PLAN.md   step through a plan interactively (TUI)
  rollator run  [flags] PLAN.md   run every step without stopping (CI)
  rollator list PLAN.md           show the steps rollator found
  rollator PLAN.md                step on a terminal; run when CI is set or output isn't a terminal

Flags:
`

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	var out io.Writer = os.Stdout
	if !tty {
		out = plainWriter{os.Stdout}
	}
	os.Exit(run(os.Args[1:], out, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	mode := ""
	if len(args) > 0 {
		switch args[0] {
		case "step", "run", "list":
			mode, args = args[0], args[1:]
		}
	}

	fs := flag.NewFlagSet("rollator", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		dir      = fs.String("C", "", "run commands from `dir` (default: the current directory)")
		strict   = fs.Bool("strict", false, "fail the run if any step is unchecked or manual")
		timeout  = fs.Duration("timeout", 0, "per-block timeout (default: the plan's, else 5m)")
		jsonOut  = fs.String("report-json", "", "write a JSON report to `file`")
		junitOut = fs.String("report-junit", "", "write a JUnit XML report to `file`")
		noTmux   = fs.Bool("no-tmux", false, "step: run the shell hidden, even inside tmux")
		noTimes  = fs.Bool("no-times", false, "step: start with block timestamps hidden (t toggles them)")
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

	workdir := *dir
	if workdir == "" {
		workdir, _ = os.Getwd()
	}
	scratch, err := os.MkdirTemp("", "rollator-")
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	defer os.RemoveAll(scratch)

	opts := runner.Options{Strict: *strict, Include: includes, Timeout: *timeout}
	var rep *runner.Report

	switch mode {
	case "run":
		sess, err := shell.NewPipe(workdir, scratch)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		defer sess.Close()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		rep = runAll(ctx, runner.New(p, sess), opts, stdout)
	case "step":
		var sess shell.Session
		if os.Getenv("TMUX") != "" && !*noTmux {
			t, err := shell.NewTmux(workdir, scratch, os.Getenv("TMUX_PANE"))
			if err != nil {
				fmt.Fprintln(stderr, "rollator:", err)
				return 2
			}
			sess = t
		} else {
			pp, err := shell.NewPipe(workdir, scratch)
			if err != nil {
				fmt.Fprintln(stderr, "rollator:", err)
				return 2
			}
			sess = pp
		}
		defer sess.Close()
		rep, err = tui.Run(runner.New(p, sess), opts, !*noTimes)
		if err != nil {
			fmt.Fprintln(stderr, "rollator:", err)
			return 2
		}
		printSummary(rep, stdout)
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
	if tty {
		r.OnStepStart = func(st *plan.Step) { fmt.Fprintf(w, "  …  %s", st.Title) }
	}
	r.OnStepDone = func(res *runner.StepResult) {
		if tty {
			fmt.Fprint(w, "\r\033[K")
		}
		printStep(w, res)
	}
	rep := r.RunAll(ctx, o)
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

// tty is whether stdout gets colors and a progress line.
var tty = isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == ""

var ansiRe = regexp.MustCompile("\033\\[[0-9;]*[A-Za-z]")

// plainWriter strips ANSI escapes when stdout isn't a terminal.
type plainWriter struct{ w io.Writer }

func (p plainWriter) Write(b []byte) (int, error) {
	if _, err := p.w.Write(ansiRe.ReplaceAll(b, nil)); err != nil {
		return 0, err
	}
	return len(b), nil
}
