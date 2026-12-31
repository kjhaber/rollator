package shell

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Pipe is a headless session: bash reading commands from a pipe. Its own
// stdout is the control channel, which only rollator's done markers use.
type Pipe struct {
	blocks
	cmd  *exec.Cmd
	in   io.WriteCloser
	dead chan struct{}
	mu   sync.Mutex // one block at a time

	ready    chan struct{} // closed once bash has set its traps
	curMu    sync.Mutex
	cur      *pending // the block bash is running, until its done marker comes
	detached bool     // {background=true}: Close stops this foreground command
}

const (
	doneMarker  = "__ROLLATOR_DONE__"
	readyMarker = "__ROLLATOR_READY__"
)

// NewPipe starts bash in workdir. Block files go under scratch.
func NewPipe(workdir, scratch string) (*Pipe, error) {
	wd, err := realDir(workdir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("bash", "--noprofile", "--norc")
	cmd.Dir = wd
	cmd.Env = append(os.Environ(), "PWD="+wd)
	// Its own process group: a Ctrl-C or hangup at the terminal goes to the
	// terminal's foreground group, so it reaches rollator, which interrupts
	// the block itself and keeps the session for cleanup.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errLog, err := os.Create(filepath.Join(scratch, "shell.stderr"))
	if err != nil {
		return nil, err
	}
	cmd.Stderr = errLog
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &Pipe{blocks: blocks{scratch: scratch}, cmd: cmd, in: in, dead: make(chan struct{})}
	// Ctrl-C stops the whole block, as at a terminal, not just the command
	// it's waiting on: a wait loop would just start its next sleep. (bash
	// runs the trap once the child ends; `return` leaves the sourced block.)
	// Wait for it: a signal before bash has read the trap would kill it.
	if _, err := io.WriteString(in, "trap 'return 130 2>/dev/null' INT; echo "+readyMarker+"\n"); err != nil {
		return nil, err
	}
	p.ready = make(chan struct{})
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			p.finished(sc.Text())
		}
		cmd.Wait()
		errLog.Close()
		close(p.dead)
	}()
	select {
	case <-p.ready:
		return p, nil
	case <-p.dead:
		return nil, errors.New("the shell didn't start")
	case <-time.After(10 * time.Second):
		p.cmd.Process.Kill()
		return nil, errors.New("the shell didn't start")
	}
}

type pending struct {
	tag  string
	done chan struct{}
}

// finished takes a line from bash's stdout: a block's done marker.
func (p *Pipe) finished(line string) {
	if line == readyMarker {
		close(p.ready)
		return
	}
	p.curMu.Lock()
	defer p.curMu.Unlock()
	if p.cur != nil && line == doneMarker+" "+p.cur.tag {
		close(p.cur.done)
		p.cur = nil
		p.detached = false
	}
}

func (p *Pipe) busy() bool {
	p.curMu.Lock()
	defer p.curMu.Unlock()
	return p.cur != nil
}

func (p *Pipe) Run(ctx context.Context, code string) (Result, error) {
	return p.RunBlock(ctx, code, BlockOpts{})
}

// RunBlock runs one of a demo's blocks. When ctx ends it sends the block's
// signal, and if the block hasn't ended within Grace, returns a
// StuckError, leaving it running.
func (p *Pipe) RunBlock(ctx context.Context, code string, o BlockOpts) (Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy() {
		notify(o.Started, "")
		return Result{}, &BusyError{Procs: p.Running()}
	}
	dir, err := p.next(code)
	notify(o.Started, dir)
	if err != nil {
		return Result{}, err
	}
	r := Result{Dir: dir}
	select {
	case <-p.dead:
		return r, errors.New("shell exited")
	default:
	}
	tag := filepath.Base(dir)
	cur := &pending{tag: tag, done: make(chan struct{})}
	p.curMu.Lock()
	p.cur = cur
	p.curMu.Unlock()
	if _, err := fmt.Fprintf(p.in, "%s; echo %s %s\n", runLine(dir), doneMarker, tag); err != nil {
		p.curMu.Lock()
		p.cur = nil
		p.detached = false
		p.curMu.Unlock()
		return r, fmt.Errorf("shell exited: %w", err)
	}
	// The step is moving on: the command keeps the session busy until it ends.
	// Closing the session stops it. A command that ignored its signal is not
	// marked this way, so Close leaves it for the person to kill.
	if o.Background {
		p.curMu.Lock()
		p.detached = true
		p.curMu.Unlock()
		return r, nil
	}
	stop := ctx.Done()
	var grace <-chan time.Time
	var recheck <-chan time.Time
	signalled := map[int]bool{}
	send := func() {
		// Each process once: a second Ctrl-C means "force quit" to some.
		for _, pr := range descendants(p.cmd.Process.Pid) {
			if !signalled[pr.PID] {
				signalled[pr.PID] = true
				syscall.Kill(pr.PID, o.signal())
			}
		}
		recheck = time.After(100 * time.Millisecond)
	}
	for {
		select {
		case <-cur.done:
			r.Exit, _ = readExit(dir)
			if grace != nil {
				return r, ctx.Err()
			}
			return r, nil
		case <-p.dead:
			return r, errors.New("shell exited during the block (did it call `exit`?)")
		case <-stop:
			stop = nil
			if o.signal() == syscall.SIGINT {
				p.cmd.Process.Signal(syscall.SIGINT) // the trap: leave the block
			}
			send()
			grace = time.After(Grace)
		case <-recheck:
			// A Ctrl-C that lands just before the block starts its command
			// would miss it: signal what the block has started since.
			send()
		case <-grace:
			return r, &StuckError{Signal: o.signal(), Procs: p.Running()}
		}
	}
}

// Signal sends sig to the running block's processes. For SIGINT, bash
// gets it too, and leaves the block once the command it waits on ends.
func (p *Pipe) Signal(sig syscall.Signal) error {
	if !p.busy() {
		return nil
	}
	signalProcs(descendants(p.cmd.Process.Pid), sig)
	if sig == syscall.SIGINT {
		return p.cmd.Process.Signal(sig)
	}
	return nil
}

// Running lists the processes of a block that is still running: under
// the shell, or the shell itself when the block is a loop of builtins.
func (p *Pipe) Running() []Proc {
	if !p.busy() {
		return nil
	}
	if ps := descendants(p.cmd.Process.Pid); len(ps) > 0 {
		return ps
	}
	return []Proc{{p.cmd.Process.Pid, "bash, the demo's shell"}}
}

func (p *Pipe) Vars(ctx context.Context, names []string) (map[string]string, error) {
	r, err := p.Run(ctx, varsCode(names))
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(r.Dir) // the values may be secrets
	return parseVars(names, r.Stdout()), nil
}

func (p *Pipe) Close() error {
	// A command left in the foreground on purpose is stopped with the
	// session. A command that ignored its stop signal is not: rollator
	// reports it instead. Jobs a finished block started with & are not
	// either; those are the demo's to stop.
	p.curMu.Lock()
	stop := p.detached
	p.curMu.Unlock()
	hangup := func() {
		if p.cmd.Process == nil {
			return
		}
		signalProcs(descendants(p.cmd.Process.Pid), syscall.SIGHUP)
	}
	if stop {
		hangup()
	}
	p.in.Close()
	select {
	case <-p.dead:
	case <-time.After(2 * time.Second):
		if stop {
			hangup() // a child that started after the first signal
		}
		p.cmd.Process.Kill()
		<-p.dead
	}
	return nil
}

var _ Session = (*Pipe)(nil)

func (p *Pipe) Snapshot(ctx context.Context, exclude []string) ([]byte, error) {
	r, err := p.Run(ctx, snapshotCode(exclude))
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(r.Dir)
	return []byte(r.Stdout()), nil
}

func (p *Pipe) Alive() bool {
	select {
	case <-p.dead:
		return false
	default:
		return true
	}
}
