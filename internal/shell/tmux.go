package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tmux is a session whose bash lives in a tmux pane. Rollator types each
// block's run line into it; the person can type into the same shell, with
// all the plan's variables, between steps.
type Tmux struct {
	blocks
	Pane string // tmux pane id, e.g. %12
	mu   sync.Mutex
}

// rc sets up the pane's shell. The typed line for block N is
//
//	__rp N ROWS [q]; source "$__RD/cmd.sh" </dev/null >"$__RD/stdout" 2>"$__RD/stderr"; __rx $?
//
// __rp erases that line (ROWS rows) and shows the block's code; __rx records
// the exit status and shows the output. With q (rollator's own reads, such
// as variables to redact) nothing is shown. `source` stays at top level, not
// in a function, so a block's `declare` still makes globals.
const rc = `PS1='\[\e[2m\]rollator \w\[\e[0m\]\n\$ '
HISTCONTROL=ignorespace
__rp() {
  __RD="$__RB/block-$(printf '%03d' "$1")"; __RQ=$3
  printf '\e[%sA\r\e[J' "$2"
  [ -n "$__RQ" ] || { printf '\e[2m── block %s\e[0m\n' "$1"; sed 's/^/  /' "$__RD/cmd.sh"; printf '\e[2m── output\e[0m\n'; }
}
__rx() {
  echo "$1" >"$__RD/exit.tmp"; mv "$__RD/exit.tmp" "$__RD/exit"
  [ -n "$__RQ" ] || { cat "$__RD/stdout"; cat "$__RD/stderr" >&2; printf '\e[2m── exit %s\e[0m\n' "$1"; }
  return "$1"
}
`

// NewTmux splits target (a tmux window or pane) and starts bash in the new
// pane, in workdir. Block files go under scratch.
func NewTmux(workdir, scratch, target string) (*Tmux, error) {
	wd, err := realDir(workdir)
	if err != nil {
		return nil, err
	}
	rcPath := filepath.Join(scratch, "rollator.bashrc")
	if err := os.WriteFile(rcPath, []byte("__RB="+q(scratch)+"\n"+rc), 0o600); err != nil {
		return nil, err
	}
	// Below rollator (-v), with the steps keeping most of the window.
	args := []string{"split-window", "-d", "-v", "-l", "35%", "-P", "-F", "#{pane_id}", "-c", wd}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "env", "PWD="+wd, "bash", "--noprofile", "--rcfile", rcPath, "-i")
	out, err := exec.Command("tmux", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tmux split-window: %v: %s", err, out)
	}
	return &Tmux{blocks: blocks{scratch: scratch}, Pane: strings.TrimSpace(string(out))}, nil
}

func (t *Tmux) alive() bool {
	out, err := exec.Command("tmux", "display-message", "-p", "-t", t.Pane, "#{pane_dead}").Output()
	return err == nil && strings.TrimSpace(string(out)) == "0"
}

func (t *Tmux) send(keys ...string) error {
	return exec.Command("tmux", append([]string{"send-keys", "-t", t.Pane}, keys...)...).Run()
}

func (t *Tmux) Run(ctx context.Context, code string) (Result, error) {
	return t.RunNotify(ctx, code, nil)
}

// RunNotify is Run, sending the block's dir on started (then closing it)
// as soon as the block's files exist.
func (t *Tmux) RunNotify(ctx context.Context, code string, started chan<- string) (Result, error) {
	return t.run(ctx, code, started, false)
}

func (t *Tmux) run(ctx context.Context, code string, started chan<- string, quiet bool) (Result, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	dir, err := t.next(code)
	notify(started, dir)
	if err != nil {
		return Result{}, err
	}
	r := Result{Dir: dir}
	if !t.alive() {
		return r, errors.New("shell exited")
	}
	// A leading space keeps the line out of history.
	flag := ""
	if quiet {
		flag = " q"
	}
	rest := fmt.Sprintf(`%s; source "$__RD/cmd.sh" </dev/null >"$__RD/stdout" 2>"$__RD/stderr"; __rx $?`, flag)
	head := fmt.Sprintf(" __rp %d ", t.number(dir))
	rows := t.rows(len("$ ") + len(head) + 2 + len(rest)) // the prompt's last line is "$ "
	if quiet {
		rows++ // also erase the prompt's first line, which the next prompt repeats
	}
	line := head + strconv.Itoa(rows) + rest
	if err := t.send("-l", line); err != nil {
		return r, err
	}
	if err := t.send("Enter"); err != nil {
		return r, err
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var interruptedAt time.Time
	for range tick.C {
		if n, ok := readExit(dir); ok {
			r.Exit = n
			if !interruptedAt.IsZero() {
				return r, ctx.Err()
			}
			return r, nil
		}
		if !t.alive() {
			return r, errors.New("shell exited during the block (did it call `exit`?)")
		}
		if ctx.Err() != nil {
			switch {
			case interruptedAt.IsZero():
				interruptedAt = time.Now()
				t.send("C-c")
			case time.Since(interruptedAt) > 2*time.Second:
				// An interactive shell drops the rest of the line on ^C,
				// so the exit file may never come.
				r.Exit = 130
				return r, ctx.Err()
			}
		}
	}
	return r, nil
}

func (t *Tmux) Vars(ctx context.Context, names []string) (map[string]string, error) {
	r, err := t.run(ctx, varsCode(names), nil, true)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(r.Dir) // the values may be secrets
	return parseVars(names, r.Stdout()), nil
}

func (t *Tmux) Close() error {
	return exec.Command("tmux", "kill-pane", "-t", t.Pane).Run()
}

var _ Session = (*Tmux)(nil)

// number is the block number in a block dir's name.
func (t *Tmux) number(dir string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(filepath.Base(dir), "block-"))
	return n
}

// rows is how many pane rows a typed line of n columns takes.
func (t *Tmux) rows(n int) int {
	out, err := exec.Command("tmux", "display-message", "-p", "-t", t.Pane, "#{pane_width}").Output()
	w, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || w <= 0 {
		return 1
	}
	return (n + w - 1) / w
}
