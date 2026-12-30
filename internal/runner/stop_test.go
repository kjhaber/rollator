package runner

import (
	"context"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/shell"
)

func failing(br *BlockResult) string {
	for _, c := range br.Checks {
		if !c.Pass {
			return c.Check + ": " + c.Message
		}
	}
	return ""
}

func TestBlockTimeout(t *testing.T) {
	r := newRunner(t, "# x\n")
	b := &plan.Block{}
	if d := r.BlockTimeout(Options{}, b); d != 15*time.Second {
		t.Errorf("default %s, want 15s", d)
	}
	r.Plan.Meta.Timeout = "40s"
	if d := r.BlockTimeout(Options{}, b); d != 40*time.Second {
		t.Errorf("plan's %s", d)
	}
	if d := r.BlockTimeout(Options{Timeout: time.Minute}, b); d != time.Minute {
		t.Errorf("--timeout %s", d)
	}
	b.Timeout = 2 * time.Second
	if d := r.BlockTimeout(Options{Timeout: time.Minute}, b); d != 2*time.Second {
		t.Errorf("block's own %s", d)
	}
}

// In a run, a timeout stops the command with its signal and fails the step.
func TestTimeoutStopsAndFails(t *testing.T) {
	r := newRunner(t, "# x\n\n## Hangs\n\n```sh {timeout=500ms}\nsleep 30\n```\n\n## Next\n\n```sh\necho next\n```\n\n```expect\nnext\n```\n")
	began := time.Now()
	rep := r.RunAll(context.Background(), Options{})
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
	st := rep.step("hangs")
	if st.Status != Failed {
		t.Fatalf("status %s, want failed (error %q)", st.Status, st.Blocks[0].Error)
	}
	msg := failing(st.Blocks[0])
	for _, want := range []string{"Command 'sleep 30' timed out after 500ms", "SIGINT (ctrl-c)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}
	if !st.Blocks[0].TimedOut {
		t.Error("TimedOut not set")
	}
	if s := rep.step("next").Status; s != Passed {
		t.Errorf("next step %s", s)
	}
}

// {signal=KILL} for a command that ignores Ctrl-C.
func TestTimeoutWithAnotherSignal(t *testing.T) {
	r := newRunner(t, "# x\n\n## Stubborn\n\n```sh {timeout=500ms signal=KILL}\n(trap '' INT; exec sleep 30)\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	st := rep.step("stubborn")
	if st.Status != Failed || len(st.Blocks[0].Stuck) != 0 {
		t.Fatalf("status %s, stuck %v", st.Status, st.Blocks[0].Stuck)
	}
	if msg := failing(st.Blocks[0]); !strings.Contains(msg, "SIGKILL") {
		t.Errorf("message: %s", msg)
	}
}

// A command its signal doesn't stop is left running and reported, with
// what to do; later steps are skipped (the shell is busy) and cleanup
// runs in a revived shell.
func TestStuckCommandIsReported(t *testing.T) {
	r := newRunner(t, "# x\n\n## Stubborn\n\n```sh {timeout=500ms}\n(trap '' INT; exec sleep 31)\n```\n\n## Next\n\n```sh\necho next\n```\n\n## Cleanup\n\n```sh\necho tidy\n```\n")
	revived := false
	r.Revive = func(ctx context.Context) (shell.Session, error) {
		revived = true
		s, err := shell.NewPipe(t.TempDir(), t.TempDir())
		if err == nil {
			t.Cleanup(func() { s.Close() })
		}
		return s, err
	}
	rep := r.RunAll(context.Background(), Options{})
	br := rep.step("stubborn").Blocks[0]
	if len(br.Stuck) == 0 {
		t.Fatalf("no stuck processes; %+v", br)
	}
	pid := br.Stuck[0].PID
	defer syscall.Kill(pid, syscall.SIGKILL)
	msg := failing(br)
	for _, want := range []string{
		"Command '(trap '' INT; exec sleep 31)' timed out after 500ms.",
		fmt.Sprintf("Sending SIGINT (ctrl-c) failed to stop the process (id %d).", pid),
		fmt.Sprintf("Recommended next step: kill process with 'kill -9 %d'", pid),
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if s := rep.step("stubborn").Status; s != Failed {
		t.Errorf("stubborn %s", s)
	}
	if s := rep.step("next"); s.Status != Skipped || !strings.Contains(s.Error, "still running") {
		t.Errorf("next: %s %q", s.Status, s.Error)
	}
	if s := rep.step("cleanup"); s.Status != Passed || !revived {
		t.Errorf("cleanup %s, revived %v", s.Status, revived)
	}
}

// In the stepper a timeout doesn't stop anything: the command runs on,
// and the step fails once it ends.
func TestTimeoutInTheStepperWaits(t *testing.T) {
	r := newRunner(t, "# x\n\n## Slow\n\n```sh {timeout=300ms}\nsleep 1; echo done\n```\n\n```expect\ndone\n```\n")
	res := r.RunStep(context.Background(), r.Plan.Steps[0], Options{KeepRunningPastTimeout: true}, Hooks{})
	br := res.Blocks[0]
	if br.Stdout != "done\n" {
		t.Errorf("stdout %q: it was stopped", br.Stdout)
	}
	if res.Status != Failed || !br.TimedOut {
		t.Fatalf("status %s, timed out %v", res.Status, br.TimedOut)
	}
	if msg := failing(br); !strings.Contains(msg, "past its 300ms timeout") {
		t.Errorf("message: %s", msg)
	}
}

// {interrupt=…}: the plan presses Ctrl-C itself, for commands that run
// until stopped. The signal's exit status isn't a failure.
func TestPlanInterrupt(t *testing.T) {
	for _, attrs := range []string{"interrupt=500ms", "interrupt=500ms signal=TERM"} {
		r := newRunner(t, "# x\n\n## Follow\n\n```sh {"+attrs+"}\necho hi; sleep 30\n```\n\n```expect\nhi\n```\n")
		rep := r.RunAll(context.Background(), Options{})
		if st := rep.step("follow"); st.Status != Passed {
			t.Errorf("%s: %s %q %s", attrs, st.Status, st.Blocks[0].Error, failing(st.Blocks[0]))
		}
	}
}

// The countdown shows for timeouts of 10s or more, once the larger of 5s
// and a quarter of the timeout is left.
func TestCountdown(t *testing.T) {
	for _, c := range []struct {
		timeout, elapsed time.Duration
		show             bool
		left             time.Duration
	}{
		{15 * time.Second, 9 * time.Second, false, 0},
		{15 * time.Second, 10 * time.Second, true, 5 * time.Second},
		{15 * time.Second, 14500 * time.Millisecond, true, 500 * time.Millisecond},
		{15 * time.Second, 16 * time.Second, true, 0}, // past it: 0 left
		{5 * time.Second, 4 * time.Second, false, 0},  // too short to bother
		{2 * time.Minute, 89 * time.Second, false, 0},
		{2 * time.Minute, 90 * time.Second, true, 30 * time.Second},
		{20 * time.Second, 15 * time.Second, true, 5 * time.Second},
	} {
		left, show := Countdown(c.timeout, c.elapsed)
		if show != c.show || (show && left != c.left) {
			t.Errorf("Countdown(%s, %s) = %s %v, want %s %v", c.timeout, c.elapsed, left, show, c.left, c.show)
		}
	}
}

// In the stepper, interrupting a block that's already past its timeout
// fails the step for the timeout.
func TestInterruptPastTheTimeout(t *testing.T) {
	r := newRunner(t, "# x\n\n## Slow\n\n```sh {timeout=300ms}\nsleep 30\n```\n")
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	res := r.RunStep(ctx, r.Plan.Steps[0], Options{KeepRunningPastTimeout: true}, Hooks{})
	if res.Status != Failed || !res.Blocks[0].TimedOut {
		t.Fatalf("status %s, timed out %v, error %q", res.Status, res.Blocks[0].TimedOut, res.Blocks[0].Error)
	}
	if msg := failing(res.Blocks[0]); !strings.Contains(msg, "past its 300ms timeout") {
		t.Errorf("message: %s", msg)
	}
}

// While a stuck command holds the shell, another block errors, saying
// what to do.
func TestBusyShell(t *testing.T) {
	r := newRunner(t, "# x\n\n## Stubborn\n\n```sh {timeout=300ms}\n(trap '' INT; exec sleep 34)\n```\n\n## Next\n\n```sh\necho next\n```\n")
	st := r.RunStep(context.Background(), r.Plan.Steps[0], Options{}, Hooks{})
	pid := st.Blocks[0].Stuck[0].PID
	defer syscall.Kill(pid, syscall.SIGKILL)
	next := r.RunStep(context.Background(), r.Plan.Steps[1], Options{}, Hooks{})
	want := fmt.Sprintf("the shell is busy: process %d (sleep 34) is still running. Recommended next step: kill process with 'kill -9 %d'.", pid, pid)
	if next.Status != Errored || next.Blocks[0].Error != want {
		t.Errorf("%s %q\nwant %q", next.Status, next.Blocks[0].Error, want)
	}
}

// A failed block carries its if-fails guidance into the result and the
// reports; a passing one doesn't.
func TestIfFailsGuidance(t *testing.T) {
	r := newRunner(t, "# x\n\n## Ok\n\n```sh\ntrue\n```\n\n```if-fails\nnever shown\n```\n\n"+
		"## Bad\n\n```sh\nfalse\n```\n\n```if-fails\nIs the server up?\n```\n\n"+
		"## Slow\n\n```sh {timeout=300ms}\nsleep 30\n```\n\n```if-fails\ngeneral\n```\n\n```if-fails timeout\nThe queue may be stuck.\n```\n")
	rep := r.RunAll(context.Background(), Options{})
	if g := rep.step("ok").Blocks[0].Guidance; g != "" {
		t.Errorf("passing block: %q", g)
	}
	if g := rep.step("bad").Blocks[0].Guidance; g != "Is the server up?" {
		t.Errorf("failed block: %q", g)
	}
	if g := rep.step("slow").Blocks[0].Guidance; g != "The queue may be stuck." {
		t.Errorf("timed-out block: %q", g)
	}
	if j := string(rep.JSON()); !strings.Contains(j, `"if_fails": "Is the server up?"`) {
		t.Errorf("JSON lacks it:\n%s", j)
	}
	if x := string(rep.JUnit()); !strings.Contains(x, "Is the server up?") {
		t.Errorf("JUnit lacks it:\n%s", x)
	}
}
