package runner

import (
	"context"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A named session starts from rollator's environment, not from variables
// the default session has set since. Each keeps what it sets.
func TestNamedSessionsDoNotShareState(t *testing.T) {
	r := newRunner(t, "# x\n\n## Both\n\n"+
		"```sh\nmarker=from-default\nprintf '%s\\n' \"$marker\"\n```\n\n```expect\nfrom-default\n```\n\n"+
		"```sh {session=other}\nprintf 'other sees [%s]\\n' \"${marker-unset}\"\nown=from-other\nprintf 'own=%s\\n' \"$own\"\n```\n\n"+
		"```expect\nother sees [unset]\nown=from-other\n```\n\n"+
		"```sh\nprintf 'default still %s [%s]\\n' \"$marker\" \"${own-unset}\"\n```\n\n"+
		"```expect\ndefault still from-default [unset]\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	st := rep.step("both")
	if st.Status != Passed {
		t.Fatalf("status %s\n%s", st.Status, sessionDump(st))
	}
}

// A background block returns and later blocks run in another session.
// The background session stays busy.
func TestBackgroundBlockLetsAnotherSessionRun(t *testing.T) {
	r := newRunner(t, "# x\n\n## Work\n\n"+
		"```sh {session=server background=true}\nsleep 30\n```\n\n"+
		"```sh\necho done\n```\n\n```expect\ndone\n```\n\n"+
		"```sh {session=server}\necho next\n```\n")
	start := time.Now()
	res := r.RunStep(context.Background(), r.Plan.Steps[0], Options{Timeout: 500 * time.Millisecond}, Hooks{})
	if time.Since(start) > 3*time.Second {
		t.Fatalf("step took %s; a background command should not be waited on", time.Since(start).Round(time.Millisecond))
	}
	if len(res.Blocks) != 3 {
		t.Fatalf("blocks %d, want the other session's command and then the busy one\n%s", len(res.Blocks), sessionDump(res))
	}
	if res.Blocks[1].Stdout != "done\n" {
		t.Errorf("other session: stdout %q", res.Blocks[1].Stdout)
	}
	if res.Status != Errored || !strings.Contains(res.Blocks[2].Error, "busy") {
		t.Fatalf("status %s, third block %q; want the server session busy", res.Status, res.Blocks[2].Error)
	}
}

// A command that won't stop only blocks its own session. A later step
// that uses another session still runs.
func TestStuckSessionDoesNotBlockAnother(t *testing.T) {
	r := newRunner(t, "# x\n\n## Stubborn\n\n```sh {session=server timeout=300ms}\n(trap '' INT; exec sleep 31)\n```\n\n"+
		"## Next\n\n```sh\necho ok\n```\n\n```expect\nok\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	br := rep.step("stubborn").Blocks[0]
	if len(br.Stuck) == 0 {
		t.Fatalf("no stuck processes; %+v", br)
	}
	defer syscall.Kill(br.Stuck[0].PID, syscall.SIGKILL)
	if s := rep.step("stubborn").Status; s != Failed {
		t.Errorf("stubborn %s", s)
	}
	if s := rep.step("next"); s.Status != Passed {
		t.Errorf("next %s %q; the default session is free", s.Status, s.Error)
	}
}

// Variables set before a background block are snapshotted while the
// session is still free. The snapshot after the step can't see them:
// the session is busy.
func TestSnapshotBeforeBackground(t *testing.T) {
	r := newRunner(t, "# x\n\n## S\n\n```sh {session=server}\nkept=yes\n```\n\n```sh {session=server background=true}\nsleep 30\n```\n")
	var saw string
	r.Checkpoint = func(ctx context.Context) {
		s, ok := r.Opened("server")
		if !ok {
			return
		}
		b, err := s.Snapshot(ctx, nil)
		if err == nil && strings.Contains(string(b), "kept=") {
			saw = string(b)
		}
	}
	res := r.RunStep(context.Background(), r.Plan.Steps[0], Options{Timeout: time.Second}, Hooks{})
	if res.Status == Errored {
		t.Fatal(sessionDump(res))
	}
	if !strings.Contains(saw, `kept="yes"`) && !strings.Contains(saw, "kept=yes") {
		t.Fatalf("snapshot before the background block:\n%s", saw)
	}
}

func sessionDump(st *StepResult) string {
	var b strings.Builder
	for i, br := range st.Blocks {
		b.WriteString(strings.Repeat("-", 20) + "\n")
		b.WriteString(br.Error + "\n")
		for _, c := range br.Checks {
			if !c.Pass {
				b.WriteString(c.Message + "\n")
			}
		}
		_ = i
	}
	return b.String()
}
