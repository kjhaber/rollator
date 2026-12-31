package shell

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// BlockOpts says how to run one of a demo's command blocks.
type BlockOpts struct {
	// Started gets the block's dir as soon as its files exist; then it's
	// closed. Optional.
	Started chan<- string
	// Signal stops the block when ctx ends. Zero means SIGINT, which
	// Ctrl-C sends at a terminal.
	Signal syscall.Signal
	// Background starts the block and returns without waiting. The session
	// stays busy until the command ends.
	Background bool
}

func (o BlockOpts) signal() syscall.Signal {
	if o.Signal == 0 {
		return syscall.SIGINT
	}
	return o.Signal
}

// Grace is how long a stopped block has to end before Run gives up on it
// and reports it stuck.
var Grace = 2 * time.Second

// Proc is a process of a block that is still running.
type Proc struct {
	PID     int
	Command string
}

// StuckError is Run's error when the block didn't end within Grace of its
// signal. Nothing kills it: it keeps running, the session is busy until it
// ends, and the person decides what to do (kill -9 PID, say).
type StuckError struct {
	Signal syscall.Signal
	Procs  []Proc
}

func (e *StuckError) Error() string {
	return fmt.Sprintf("%s didn't stop the command within %s: %s still running", SignalName(e.Signal), Grace, procList(e.Procs))
}

// BusyError is Run's error while an earlier, stuck block still runs.
type BusyError struct{ Procs []Proc }

func (e *BusyError) Error() string {
	return "the shell is busy: " + procList(e.Procs) + " still running"
}

func procList(ps []Proc) string {
	var s []string
	for _, p := range ps {
		s = append(s, fmt.Sprintf("process %d (%s)", p.PID, p.Command))
	}
	if len(s) == 0 {
		return "it is"
	}
	return strings.Join(s, ", ") + map[bool]string{true: " is", false: " are"}[len(s) == 1]
}

// SignalName is a signal as people write it: "SIGINT (ctrl-c)", "SIGKILL".
func SignalName(s syscall.Signal) string {
	n := "SIG" + strings.TrimPrefix(signalNames[s], "SIG")
	if s == syscall.SIGINT {
		n += " (ctrl-c)"
	}
	return n
}

var signalNames = map[syscall.Signal]string{
	syscall.SIGINT: "INT", syscall.SIGTERM: "TERM", syscall.SIGKILL: "KILL",
	syscall.SIGHUP: "HUP", syscall.SIGQUIT: "QUIT",
}

// ParseSignal reads a block's signal attribute: INT, TERM, KILL, HUP or
// QUIT, with or without SIG, any case.
func ParseSignal(s string) (syscall.Signal, error) {
	n := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(s)), "SIG")
	for sig, name := range signalNames {
		if name == n {
			return sig, nil
		}
	}
	return 0, fmt.Errorf("unknown signal %q (use INT, TERM, KILL, HUP or QUIT)", s)
}

// processes lists every process: pid, parent, process group, command.
type process struct {
	pid, ppid, pgid int
	cmd             string
}

func processes() []process {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,pgid=,command=").Output()
	if err != nil {
		return nil
	}
	var ps []process
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		pgid, _ := strconv.Atoi(f[2])
		ps = append(ps, process{pid, ppid, pgid, strings.Join(f[3:], " ")})
	}
	return ps
}

// descendants lists the processes under pid, nearest first.
func descendants(pid int) []Proc {
	all := processes()
	var out []Proc
	parents := map[int]bool{pid: true}
	for changed := true; changed; {
		changed = false
		for _, p := range all {
			if parents[p.ppid] && !parents[p.pid] {
				parents[p.pid] = true
				out = append(out, Proc{p.pid, p.cmd})
				changed = true
			}
		}
	}
	return out
}

func signalProcs(ps []Proc, sig syscall.Signal) {
	for _, p := range ps {
		syscall.Kill(p.PID, sig)
	}
}
