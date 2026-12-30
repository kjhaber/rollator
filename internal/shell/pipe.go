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
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string
	dead  chan struct{}
	mu    sync.Mutex // one block at a time
}

const doneMarker = "__ROLLATOR_DONE__"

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
	p := &Pipe{blocks: blocks{scratch: scratch}, cmd: cmd, in: in, lines: make(chan string, 16), dead: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			p.lines <- sc.Text()
		}
		cmd.Wait()
		errLog.Close()
		close(p.dead)
	}()
	return p, nil
}

func (p *Pipe) Run(ctx context.Context, code string) (Result, error) {
	return p.RunNotify(ctx, code, nil)
}

// RunNotify is Run, sending the block's dir on started (then closing it)
// as soon as the block's files exist.
func (p *Pipe) RunNotify(ctx context.Context, code string, started chan<- string) (Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	dir, err := p.next(code)
	notify(started, dir)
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
	if _, err := fmt.Fprintf(p.in, "%s; echo %s %s\n", runLine(dir), doneMarker, tag); err != nil {
		return r, fmt.Errorf("shell exited: %w", err)
	}
	interrupted := false
	var grace <-chan time.Time
	for {
		select {
		case l := <-p.lines:
			if l == doneMarker+" "+tag {
				r.Exit, _ = readExit(dir)
				if interrupted {
					return r, ctx.Err()
				}
				return r, nil
			}
		case <-p.dead:
			// Drain any marker that raced with the exit.
			return r, errors.New("shell exited during the block (did it call `exit`?)")
		case <-ctx.Done():
			if !interrupted {
				// Interrupt the block's processes, not bash itself, so the
				// session and its state survive.
				interrupted = true
				p.signalChildren("INT")
				grace = time.After(2 * time.Second)
			}
		case <-grace:
			p.signalChildren("KILL")
			grace = nil
		}
	}
}

func (p *Pipe) signalChildren(sig string) {
	exec.Command("pkill", "-"+sig, "-P", fmt.Sprint(p.cmd.Process.Pid)).Run()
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
	p.in.Close()
	select {
	case <-p.dead:
	case <-time.After(2 * time.Second):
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
