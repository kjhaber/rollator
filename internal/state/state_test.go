package state

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return &Store{Dir: t.TempDir()}
}

func deadPID(t *testing.T) int {
	t.Helper()
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	return c.Process.Pid
}

func TestBeginSaveDone(t *testing.T) {
	s := newStore(t)
	r, err := s.Begin("/plans/a.md", "/work", "/scratch")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SaveSession([]byte("X=1\n")); err != nil {
		t.Fatal(err)
	}
	r.SetPane("%7", "/tmp/tmux-501/default,1,0")
	info, err := os.Stat(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("run dir mode %v, want 0700: the snapshot may hold sensitive values", info.Mode().Perm())
	}
	if fi, err := os.Stat(filepath.Join(r.Dir, "session.sh")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("session.sh: %v %v", fi, err)
	}
	if err := r.Done(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.Dir); !os.IsNotExist(err) {
		t.Errorf("run dir still there after Done: %v", err)
	}
}

// A run whose rollator has died, on this host, for this plan, is an orphan.
// A live one isn't; nor are other plans' runs.
func TestOrphans(t *testing.T) {
	s := newStore(t)
	live, _ := s.Begin("/plans/a.md", "/work", "/scratch") // this process: alive
	dead, _ := s.Begin("/plans/a.md", "/work", "/scratch")
	dead.Info.PID = deadPID(t)
	dead.save()
	dead.SaveSession([]byte("T=/tmp/x\n"))
	other, _ := s.Begin("/plans/b.md", "/work", "/scratch")
	other.Info.PID = deadPID(t)
	other.save()
	elsewhere, _ := s.Begin("/plans/a.md", "/work", "/scratch")
	elsewhere.Info.PID = deadPID(t)
	elsewhere.Info.Host = "some-other-host"
	elsewhere.save()

	got, err := s.Orphans("/plans/a.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Dir != dead.Dir {
		t.Fatalf("orphans = %v, want just %s", dirs(got), dead.Dir)
	}
	if string(got[0].Session()) != "T=/tmp/x\n" || got[0].Info.Workdir != "/work" {
		t.Errorf("orphan read back as %+v, session %q", got[0].Info, got[0].Session())
	}
	_ = live
}

// A named session has its own snapshot, and every pane is remembered
// with the default pane still in the old field.
func TestNamedSessionRecord(t *testing.T) {
	s := newStore(t)
	r, err := s.Begin("/plans/a.md", "/work", "/scratch")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SaveSnapshot("server", []byte("PORT=9\n")); err != nil {
		t.Fatal(err)
	}
	if err := r.SetPanes([]Pane{{ID: "%1"}, {Name: "server", ID: "%2"}}, "/tmp/tmux"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(r.SnapshotPath("server"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("sessions/server.sh: %v %v", fi, err)
	}
	b, err := os.ReadFile(filepath.Join(r.Dir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var info Info
	if err := json.Unmarshal(b, &info); err != nil {
		t.Fatal(err)
	}
	if info.Pane != "%1" || info.TMUX != "/tmp/tmux" || len(info.Panes) != 2 || info.Panes[1].Name != "server" || info.Panes[1].ID != "%2" {
		t.Errorf("panes = %+v pane %q tmux %q", info.Panes, info.Pane, info.TMUX)
	}
	if string(r.Snapshot("server")) != "PORT=9\n" {
		t.Errorf("snapshot %q", r.Snapshot("server"))
	}
}

func TestNoStateDirIsNoOrphans(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "missing")}
	if got, err := s.Orphans("/plans/a.md"); err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestDefaultDir(t *testing.T) {
	t.Setenv("ROLLATOR_STATE_DIR", "")
	t.Setenv("XDG_STATE_HOME", "/xdg")
	if d := DefaultDir(); d != "/xdg/rollator" {
		t.Errorf("XDG: %s", d)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/u")
	if d := DefaultDir(); d != "/home/u/.local/state/rollator" {
		t.Errorf("home: %s", d)
	}
	t.Setenv("ROLLATOR_STATE_DIR", "/override")
	if d := DefaultDir(); d != "/override" {
		t.Errorf("override: %s", d)
	}
}

func dirs(rs []*Run) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Dir)
	}
	return out
}
