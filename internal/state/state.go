// Package state records the runs in progress, so a run that never got to
// its cleanup (rollator was killed, the machine went down) can be found
// and cleaned up later.
//
// A run's record is a directory under the store, only the user can read:
// run.json (which demo, where, which rollator process, which tmux pane)
// and session.sh, a snapshot of the demo's shell variables and functions
// for running its cleanup in a fresh shell. Variables the demo redacts are
// left out of the snapshot. The record is removed once cleanup has run.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// DefaultDir is where records live: $ROLLATOR_STATE_DIR, else
// $XDG_STATE_HOME/rollator, else ~/.local/state/rollator.
func DefaultDir() string {
	if d := os.Getenv("ROLLATOR_STATE_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "rollator")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "rollator")
}

// Store holds run records.
type Store struct{ Dir string }

// Info is what a record says about its run.
type Info struct {
	Plan    string    `json:"plan"`    // absolute path of the demo
	Workdir string    `json:"workdir"` // where its commands ran
	PID     int       `json:"pid"`     // the rollator process
	Host    string    `json:"host"`
	Started time.Time `json:"started"`
	Scratch string    `json:"scratch"`        // rollator's scratch directory
	Pane    string    `json:"pane,omitempty"` // tmux shell pane, if any
	TMUX    string    `json:"tmux,omitempty"` // its tmux server ($TMUX)
}

// Run is one run's record.
type Run struct {
	Dir  string
	Info Info
}

// Begin records a run of the demo, by this process, starting now.
func (s *Store) Begin(plan, workdir, scratch string) (*Run, error) {
	host, _ := os.Hostname()
	now := time.Now()
	dir := filepath.Join(s.Dir, "runs", fmt.Sprintf("%d-%d", os.Getpid(), now.UnixNano()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	r := &Run{Dir: dir, Info: Info{Plan: plan, Workdir: workdir, Scratch: scratch, PID: os.Getpid(), Host: host, Started: now}}
	return r, r.save()
}

func (r *Run) save() error {
	b, err := json.MarshalIndent(r.Info, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(r.Dir, "run.json"), b)
}

// SetPane records the tmux pane the run's shell is in.
func (r *Run) SetPane(pane, tmux string) error {
	r.Info.Pane, r.Info.TMUX = pane, tmux
	return r.save()
}

// SaveSession replaces the shell snapshot.
func (r *Run) SaveSession(snapshot []byte) error {
	return writeFile(filepath.Join(r.Dir, "session.sh"), snapshot)
}

// SessionPath is the snapshot's file.
func (r *Run) SessionPath() string { return filepath.Join(r.Dir, "session.sh") }

// Session is the last shell snapshot, if any.
func (r *Run) Session() []byte {
	b, _ := os.ReadFile(r.SessionPath())
	return b
}

// Done removes the record: the run's cleanup is done (or there was none).
func (r *Run) Done() error { return os.RemoveAll(r.Dir) }

// Orphans are the recorded runs of the demo, on this host, whose rollator is
// no longer running: oldest first.
func (s *Store) Orphans(plan string) ([]*Run, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	var out []*Run
	for _, e := range entries {
		dir := filepath.Join(s.Dir, "runs", e.Name())
		b, err := os.ReadFile(filepath.Join(dir, "run.json"))
		if err != nil {
			continue // half-written, or not ours
		}
		r := &Run{Dir: dir}
		if json.Unmarshal(b, &r.Info) != nil || r.Info.Plan != plan || r.Info.Host != host || alive(r.Info.PID) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Info.Started.Before(out[j].Info.Started) })
	return out, nil
}

// alive reports whether a process exists. (A reused PID reads as alive:
// the orphan is then found once that process ends.)
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// writeFile writes atomically, readable only by the user.
func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
