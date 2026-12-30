// Package shell runs a plan's command blocks in one long-lived bash, so
// variables, functions and the working directory carry from step to step,
// just as when a person pastes the steps into a terminal.
//
// Each block is written to a file and run with
//
//	source block.sh </dev/null >stdout 2>stderr; echo $? >exit
//
// in the session's shell. Sourcing (not a subshell, not a function) keeps
// every assignment global; the redirects keep the block's output off the
// control channel and stop it from reading the shell's own input.
package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Session is a persistent shell.
type Session interface {
	// Run runs one command block and waits for it. Output goes to files in
	// Result.Dir while it runs, so a viewer can tail them. If ctx ends
	// first, the block is interrupted and Run returns ctx's error; the
	// session stays usable.
	Run(ctx context.Context, code string) (Result, error)
	// Vars reads shell variables, exported or not.
	Vars(ctx context.Context, names []string) (map[string]string, error)
	Close() error
}

// Result is one finished block.
type Result struct {
	Dir  string
	Exit int
	// When the shell measured the block (zero if it can't: then callers
	// time it themselves).
	Started  time.Time
	Duration time.Duration
}

func (r Result) Stdout() string { return readFile(filepath.Join(r.Dir, "stdout")) }
func (r Result) Stderr() string { return readFile(filepath.Join(r.Dir, "stderr")) }

// Live reports the output so far of a block that is still running.
func Live(dir string) (stdout, stderr string) {
	return readFile(filepath.Join(dir, "stdout")), readFile(filepath.Join(dir, "stderr"))
}

func readFile(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

// blocks numbers and lays out each block's files under a scratch dir.
type blocks struct {
	mu      sync.Mutex
	scratch string
	n       int
}

func (b *blocks) next(code string) (dir string, err error) {
	b.mu.Lock()
	b.n++
	n := b.n
	b.mu.Unlock()
	dir = filepath.Join(b.scratch, fmt.Sprintf("block-%03d", n))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd.sh"), []byte(code), 0o600); err != nil {
		return "", err
	}
	// Create the output files up front so a viewer can tail them at once.
	for _, f := range []string{"stdout", "stderr"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// runLine is the shell line that runs one block.
func runLine(dir string) string {
	return fmt.Sprintf("source %s </dev/null >%s 2>%s; echo $? >%s",
		q(filepath.Join(dir, "cmd.sh")), q(filepath.Join(dir, "stdout")),
		q(filepath.Join(dir, "stderr")), q(filepath.Join(dir, "exit.tmp"))) +
		fmt.Sprintf("; mv %s %s", q(filepath.Join(dir, "exit.tmp")), q(filepath.Join(dir, "exit")))
}

func readExit(dir string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "exit"))
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return n, err == nil
}

// varsCode prints each variable's value, NUL-terminated.
func varsCode(names []string) string {
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "printf '%%s\\0' \"${%s-}\"\n", n)
	}
	b.WriteString("true\n")
	return b.String()
}

func parseVars(names []string, out string) map[string]string {
	vals := strings.Split(out, "\x00")
	m := map[string]string{}
	for i, n := range names {
		if i < len(vals) {
			m[n] = vals[i]
		}
	}
	return m
}

func realDir(d string) (string, error) {
	abs, err := filepath.Abs(d)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func notify(ch chan<- string, dir string) {
	if ch == nil {
		return
	}
	if dir != "" {
		ch <- dir
	}
	close(ch)
}
