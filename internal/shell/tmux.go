package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
//	__rp N ROWS WIDTH; source "$__RD/cmd.sh" </dev/null > >(tee …stdout) 2> >(tee …stderr >&2); __rx $?
//
// __rp erases that line (ROWS rows) and prints "$ " and the block's code, so
// the pane looks as if the person had pasted the command. tee shows output
// live and keeps a copy for rollator's checks; each tee marks when it has
// finished, so rollator knows the copies are complete. __rx records the
// exit status. With q (rollator's own reads, such as variables to redact),
// output goes only to the files and nothing is shown. `source` stays at top
// level, not in a function, so a block's `declare` still makes globals.
//
// The prompt's first line also shows the last command's timing, for
// commands rollator runs and ones the person types alike: start → end ·
// duration, plus the exit status when it failed. PS0 notes the start time
// (bash 5+, for EPOCHREALTIME; older bash shows no timing). Quiet reads
// leave the timing alone. __RT=0 hides it.
// The rc first takes on rollator's environment (see writeEnv) and deletes the
// file at once.
const rc = `if [ -f "$__RB/rollator.env" ]; then
  while IFS= read -r -d '' __kv; do export "$__kv" 2>/dev/null; done <"$__RB/rollator.env"
  rm -f "$__RB/rollator.env"; unset __kv
fi
PS1='\[\e[2m\]rollator \w${__R_INFO}\[\e[0m\]\n\$ '
HISTCONTROL=ignorespace
__RT=1 __R_NIL= __R_START= __R_LAST= __R_INFO=
[ -n "${EPOCHREALTIME-}" ] && PS0='${__R_NIL:0:$((__R_START=${EPOCHREALTIME/[.,]/}, 0))}'
__rollator_prompt() {
  local st=$? now d t0 t1 s
  if [ -n "$__RQ" ]; then
    __RQ=
  elif [ -n "$__R_START" ]; then
    now=${EPOCHREALTIME/[.,]/}
    d=$(( now - __R_START ))
    printf -v t0 '%(%H:%M:%S)T' $(( __R_START / 1000000 ))
    printf -v t1 '%(%H:%M:%S)T' $(( now / 1000000 ))
    if (( d < 1000000 )); then d="$(( d / 1000 ))ms"
    elif (( d < 60000000 )); then d="$(( d / 1000000 )).$(( d / 100000 % 10 ))s"
    else printf -v s '%02d' $(( d / 1000000 % 60 )); d="$(( d / 60000000 ))m${s}s"; fi
    __R_LAST="$t0 → $t1 · $d"
    (( st )) && __R_LAST+=" · exit $st"
  fi
  __R_START=
  __R_INFO=
  [ "$__RT" = 1 ] && [ -n "$__R_LAST" ] && __R_INFO="   $__R_LAST"
}
PROMPT_COMMAND=__rollator_prompt
: >"$__RB/ready"
__rp() {
  __RD="$__RB/block-$(printf '%03d' "$1")"; __RQ=$4
  local up=$2 p
  # A quiet run also erases the prompt's first line (the next prompt
  # repeats it): as many rows as it takes at this width ($3).
  if [ -n "$__RQ" ]; then
    p="rollator ${PWD/#"$HOME"/\~}${__R_INFO}"
    if [ "${3:-0}" -gt 0 ]; then up=$(( up + (${#p} + $3 - 1) / $3 )); else up=$(( up + 1 )); fi
  fi
  printf '\e[%sA\r\e[J' "$up"
  [ -n "$__RQ" ] || { printf '$ '; cat "$__RD/cmd.sh"; [ -z "$(tail -c1 "$__RD/cmd.sh")" ] || echo; }
}
__rx() {
  [ -n "$__R_START" ] && echo "$__R_START ${EPOCHREALTIME/[.,]/}" >"$__RD/time"
  echo "$1" >"$__RD/exit.tmp"; mv "$__RD/exit.tmp" "$__RD/exit"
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
	if err := writeEnv(filepath.Join(scratch, "rollator.env")); err != nil {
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
	t := &Tmux{blocks: blocks{scratch: scratch}, Pane: strings.TrimSpace(string(out))}
	// Typing before bash has read its rc would put the first block's line
	// above the prompt, where nothing erases it.
	ready := filepath.Join(scratch, "ready")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			return t, nil
		}
		if time.Now().After(deadline) || !t.alive() {
			t.Close()
			return nil, errors.New("the shell pane didn't start")
		}
	}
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
	rest := `; source "$__RD/cmd.sh" </dev/null > >(tee "$__RD/stdout"; : >"$__RD/out.done") 2> >(tee "$__RD/stderr" >&2; : >"$__RD/err.done"); __rx $?`
	if quiet {
		rest = ` q; source "$__RD/cmd.sh" </dev/null >"$__RD/stdout" 2>"$__RD/stderr"; __rx $?`
	}
	w := t.width()
	head := fmt.Sprintf(" __rp %d ", t.number(dir))
	tail := fmt.Sprintf(" %d", w) + rest
	up := rows(len("$ ")+len(head)+2+len(tail), w) // the prompt's last line is "$ "
	line := head + strconv.Itoa(up) + tail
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
			if !quiet {
				waitTees(dir)
			}
			r.Started, r.Duration = readTiming(dir)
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

// width is the pane's width in columns, or 0 if tmux won't say.
func (t *Tmux) width() int {
	out, err := exec.Command("tmux", "display-message", "-p", "-t", t.Pane, "#{pane_width}").Output()
	w, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || w < 0 {
		return 0
	}
	return w
}

// rows is how many rows of a w-wide pane a typed line of n columns takes.
func rows(n, w int) int {
	if w <= 0 {
		return 1
	}
	return (n + w - 1) / w
}

// waitTees waits for a block's tee processes to finish writing its output
// files. A background job the block started can hold a tee open for as
// long as it runs (its output still shows in the pane, as it would by
// hand), so wait only briefly: the files then hold what the block printed.
func waitTees(dir string) {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_, e1 := os.Stat(filepath.Join(dir, "out.done"))
		_, e2 := os.Stat(filepath.Join(dir, "err.done"))
		if e1 == nil && e2 == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// SetTimes shows or hides the timing on the prompt's first line.
func (t *Tmux) SetTimes(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := t.run(ctx, "__RT="+v+"\n", nil, true)
	return err
}

// readTiming reads the start and end the shell recorded for a block, in
// microseconds since the epoch. Zero values mean it couldn't (bash < 5).
func readTiming(dir string) (time.Time, time.Duration) {
	b, err := os.ReadFile(filepath.Join(dir, "time"))
	if err != nil {
		return time.Time{}, 0
	}
	var start, end int64
	if n, _ := fmt.Sscan(string(b), &start, &end); n != 2 || end < start {
		return time.Time{}, 0
	}
	return time.UnixMicro(start), time.Duration(end-start) * time.Microsecond
}

// writeEnv saves rollator's environment for the shell pane, NUL-separated,
// in a file only the user can read. A pane started by tmux otherwise gets
// the tmux server's environment, so variables exported before launching
// rollator would be missing, unlike in the pipe backend. Values may be
// secrets, so they never go on a command line. Variables that belong to
// the pane itself (tmux's, the terminal's, bash's own) are left out.
func writeEnv(path string) error {
	var b strings.Builder
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if paneOwn[name] || strings.HasPrefix(name, "BASH") || !envName.MatchString(name) {
			continue
		}
		b.WriteString(kv)
		b.WriteByte(0)
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

var (
	envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	paneOwn = map[string]bool{
		"TMUX": true, "TMUX_PANE": true, "TERM": true, "TERM_PROGRAM": true, "TERM_PROGRAM_VERSION": true,
		"COLUMNS": true, "LINES": true, "PWD": true, "OLDPWD": true, "SHLVL": true, "_": true,
		"SHELLOPTS": true, "UID": true, "EUID": true, "PPID": true, "PS1": true, "PROMPT_COMMAND": true,
	}
)

func (t *Tmux) Snapshot(ctx context.Context, exclude []string) ([]byte, error) {
	r, err := t.run(ctx, snapshotCode(exclude), nil, true)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(r.Dir)
	return []byte(r.Stdout()), nil
}

func (t *Tmux) Alive() bool { return t.alive() }
