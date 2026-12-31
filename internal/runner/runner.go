// Package runner runs a demo's steps in a shell session, checks their
// output, and records what happened for reports.
package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kjhaber/rollator/internal/check"
	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/shell"
)

// Status is a step's outcome.
type Status string

const (
	Pending   Status = "pending"
	Running   Status = "running"
	Passed    Status = "passed"    // every check passed
	Failed    Status = "failed"    // a check failed, or a person said so
	Errored   Status = "errored"   // the block couldn't finish: timeout, dead shell, bad assert
	Skipped   Status = "skipped"   // not run
	Unchecked Status = "unchecked" // ran and exited 0, but the demo states no checks: a person should look
	Manual    Status = "manual"    // no commands: a person must follow it and give the verdict
)

// Done reports whether a step needs no more attention.
func (s Status) Done() bool { return s == Passed || s == Failed || s == Errored || s == Skipped }

// Options control a run.
type Options struct {
	Strict  bool          // unchecked and manual steps fail the run
	Include []string      // step ids to run despite excludeFromRunAll
	Timeout time.Duration // per block, unless it sets its own; overrides the demo's

	// KeepRunningPastTimeout is for the stepper, where a person watches: a
	// block that outlasts its timeout is failed but not stopped. Otherwise
	// (rollator run) the timeout stops it with its signal.
	KeepRunningPastTimeout bool
}

// Runner runs one demo in one shell session.
type Runner struct {
	Plan    *plan.Plan
	Shell   shell.Session
	Results map[string]*StepResult

	// Optional: follow RunAll as it goes.
	OnStepStart  func(*plan.Step)
	OnStepDone   func(*StepResult)
	OnBlockStart func(st *plan.Step, i int, timeout time.Duration) // in RunAll and RunCleanup

	// Optional: Checkpoint runs after each step (but cleanup) that ran
	// commands, even an interrupted one, with a live context: it saves the
	// run record's shell snapshot. Revive gives RunCleanup a working shell
	// when the default session has died. ReviveSession does the same for a
	// named session. OpenSession starts a named session the first time a
	// block uses it; nil means a named session is an error.
	Checkpoint    func(ctx context.Context)
	Revive        func(ctx context.Context) (shell.Session, error)
	ReviveSession func(ctx context.Context, name string) (shell.Session, error)
	OpenSession   func(name string) (shell.Session, error)

	mu      sync.Mutex        // guards Results entries being replaced
	smu     sync.Mutex        // guards secrets
	secrets map[string]string // redacted var name -> current value

	namedMu  sync.Mutex
	named    map[string]shell.Session // sessions started by OpenSession
	retired  []shell.Session          // replaced for cleanup; still to be closed
	stuck    map[string]bool          // session name ("" is default) left busy by a command that ignored its signal
	active   string                   // session whose block RunBlock is waiting on
	reviving bool                     // RunCleanup: replace a busy or dead named session
}

// New makes a runner. Every step starts pending.
func New(p *plan.Plan, s shell.Session) *Runner {
	r := &Runner{Plan: p, Shell: s, Results: map[string]*StepResult{}, secrets: map[string]string{}}
	for _, st := range p.Steps {
		r.Results[st.ID] = &StepResult{ID: st.ID, Title: st.Title, Kind: kindName(st.Kind), Line: st.Line, Status: Pending}
	}
	return r
}

// Order is the run order: the document's, with cleanup steps moved last.
func (r *Runner) Order() []*plan.Step {
	var main, cleanup []*plan.Step
	for _, s := range r.Plan.Steps {
		if s.Kind == plan.KindCleanup {
			cleanup = append(cleanup, s)
		} else {
			main = append(main, s)
		}
	}
	return append(main, cleanup...)
}

// Hooks let a UI follow a step while it runs. They are called from the
// goroutine running the step.
type Hooks struct {
	BlockStart func(i int, dir string)      // block i's output files exist
	BlockDone  func(i int, br *BlockResult) // block i finished (br is not shared)
}

// RunStep runs a step and records its result. See Execute.
func (r *Runner) RunStep(ctx context.Context, st *plan.Step, o Options, h Hooks) *StepResult {
	res := r.Execute(ctx, st, o, h)
	r.Record(res)
	return res
}

// Record stores a step's result, replacing the previous one.
func (r *Runner) Record(res *StepResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Results[res.ID] = res
}

// Execute runs every block of a step, stopping at the first that fails, and
// returns a new result without recording it: a UI can run a step in the
// background and record the result on its own goroutine. A step without
// blocks comes back Manual.
func (r *Runner) Execute(ctx context.Context, st *plan.Step, o Options, h Hooks) *StepResult {
	res := &StepResult{ID: st.ID, Title: st.Title, Kind: kindName(st.Kind), Line: st.Line}
	if !st.Automated() {
		res.Status = Manual
		return res
	}
	if st.Kind != plan.KindCleanup {
		defer r.checkpoint(ctx)
	}
	start := time.Now()
	defer func() { res.DurationMS = time.Since(start).Milliseconds() }()

	explicit := false
	for i, b := range st.Blocks {
		br, hasChecks := r.runCheckedBlock(ctx, b, o, func(d string) {
			if h.BlockStart != nil {
				h.BlockStart(i, d)
			}
		})
		if failed(br) {
			br.Guidance = r.Redact(b.Guidance(br.TimedOut))
		}
		res.Blocks = append(res.Blocks, br)
		if h.BlockDone != nil {
			cp := *br
			h.BlockDone(i, &cp)
		}
		explicit = explicit || hasChecks
		if br.Error != "" {
			res.Status = Errored
			return res
		}
		for _, c := range br.Checks {
			if !c.Pass {
				res.Status = Failed
				return res
			}
		}
	}
	// Setup and cleanup prepare and tidy; exiting 0 is all they promise.
	if explicit || st.Kind != plan.KindNormal {
		res.Status = Passed
	} else {
		res.Status = Unchecked
	}
	return res
}

// RunSnippet runs code (say, one command picked out of block from, which
// lends it its timeout, signal and interrupt) in the session, with
// redaction but no checks. from may be nil.
func (r *Runner) RunSnippet(ctx context.Context, from *plan.Block, code string, o Options, started func(dir string)) *BlockResult {
	defer r.checkpoint(ctx)
	b := &plan.Block{Code: code}
	if from != nil {
		b.Timeout, b.Signal, b.Interrupt, b.Session = from.Timeout, from.Signal, from.Interrupt, from.Session
	}
	br, _ := r.runCheckedBlock(ctx, b, o, started)
	br.Checks = nil
	return br
}

// DefaultTimeout is a block's timeout when nothing sets one. There's no
// unlimited: a demo that waits long says so.
const DefaultTimeout = 15 * time.Second

// BlockTimeout is the block's own {timeout=}, else --timeout, else the
// demo's, else DefaultTimeout.
func (r *Runner) BlockTimeout(o Options, b *plan.Block) time.Duration {
	if b.Timeout > 0 {
		return b.Timeout
	}
	if o.Timeout > 0 {
		return o.Timeout
	}
	if d, err := time.ParseDuration(r.Plan.Meta.Timeout); err == nil && r.Plan.Meta.Timeout != "" {
		return d
	}
	return DefaultTimeout
}

// runCheckedBlock runs one block and its checks. It reports whether the
// block has checks of its own (beyond the implicit exit 0).
func (r *Runner) runCheckedBlock(ctx context.Context, b *plan.Block, o Options, started func(string)) (*BlockResult, bool) {
	if b.Background {
		return r.leaveRunning(ctx, b, started)
	}
	br := &BlockResult{Line: b.Line, Code: r.Redact(b.Code), Session: b.Session}
	asserts, err := parseAsserts(b)
	if err != nil {
		br.Error = err.Error()
		return br, false
	}
	timeout := r.BlockTimeout(o, b)
	sig := syscall.SIGINT
	if b.Signal != "" {
		sig, _ = shell.ParseSignal(b.Signal)
	}
	bctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if !o.KeepRunningPastTimeout {
		defer time.AfterFunc(timeout, func() { cancel(errTimedOut) }).Stop()
	}
	if b.Interrupt > 0 {
		defer time.AfterFunc(b.Interrupt, func() { cancel(errInterrupt) }).Stop()
	}
	sess, err := r.prepareSession(bctx, b.Session)
	if err != nil {
		br.Error = err.Error()
		return br, false
	}
	dirCh := make(chan string, 1)
	go func() {
		if d, ok := <-dirCh; ok && started != nil {
			started(d)
		}
	}()
	br.Started = time.Now()
	r.setActive(b.Session)
	sr, err := sess.RunBlock(bctx, b.Code, shell.BlockOpts{Started: dirCh, Signal: sig})
	r.setActive("")
	br.DurationMS = time.Since(br.Started).Milliseconds()
	cause := context.Cause(bctx)
	br.Dir, br.Exit = sr.Dir, sr.Exit
	if sr.Duration > 0 { // the shell measured it: more exact, and matches its prompt
		br.Started, br.DurationMS = sr.Started, sr.Duration.Milliseconds()
	}
	// Checks see the redacted output, the same as people and reports do.
	r.refreshSecrets(ctx, sess)
	out := check.Output{Stdout: r.Redact(sr.Stdout()), Stderr: r.Redact(sr.Stderr()), Exit: sr.Exit}
	br.Code, br.Stdout, br.Stderr = r.Redact(b.Code), out.Stdout, out.Stderr
	what := fmt.Sprintf("Command '%s'", r.Redact(commandName(b.Code)))
	ran := time.Duration(br.DurationMS) * time.Millisecond
	var stuck *shell.StuckError
	var busy *shell.BusyError
	accept := []int{0}
	switch {
	case errors.As(err, &busy):
		br.Error = r.Redact(err.Error()) + ". " + nextStep(busy.Procs)
		return br, false
	case errors.As(err, &stuck):
		r.markStuck(b.Session, true)
		br.Stuck = stuck.Procs
		msg := fmt.Sprintf("%s was interrupted. %s", what, stuckMessage(stuck))
		if cause == errTimedOut {
			br.TimedOut = true
			msg = fmt.Sprintf("%s timed out after %s. %s", what, timeout, stuckMessage(stuck))
			br.Checks = append(br.Checks, check.Result{Check: "timeout " + timeout.String(), Message: r.Redact(msg)})
			return br, true
		}
		br.Error = r.Redact(msg)
		return br, false
	case err != nil && cause == errTimedOut:
		br.TimedOut = true
		msg := fmt.Sprintf("%s timed out after %s; %s stopped it.", what, timeout, shell.SignalName(sig))
		br.Checks = append(br.Checks, check.Result{Check: "timeout " + timeout.String(), Message: r.Redact(msg)})
		return br, true
	case err != nil && cause == errInterrupt:
		// The demo stopped it on purpose: its signal's exit status is fine.
		accept = append(accept, 128+int(sig))
	case err != nil && o.KeepRunningPastTimeout && ran > timeout:
		// Stopped by the person after it ran past its timeout: a failure.
		br.TimedOut = true
		br.Checks = append(br.Checks, check.Result{Check: "timeout " + timeout.String(),
			Message: fmt.Sprintf("%s ran %s, past its %s timeout, and was interrupted.", what, ran.Round(100*time.Millisecond), timeout)})
		return br, true
	case err != nil:
		br.Error = r.Redact(err.Error())
		return br, false
	}
	if o.KeepRunningPastTimeout && ran > timeout {
		br.TimedOut = true
		br.Checks = append(br.Checks, check.Result{Check: "timeout " + timeout.String(),
			Message: fmt.Sprintf("%s ran %s, past its %s timeout.", what, ran.Round(100*time.Millisecond), timeout)})
	}

	if !slices.ContainsFunc(asserts, func(a *check.Assertion) bool { return strings.HasPrefix(a.String(), "exit") }) {
		br.Checks = append(br.Checks, implicitExit(out, accept...))
	}
	hasChecks := false
	if b.Expect != nil {
		hasChecks = true
		c := check.Result{Check: "expect (line " + fmt.Sprint(b.Expect.Line) + ")", Pass: true}
		match := check.Snapshot
		if b.Expect.Attrs["order"] == "any" {
			c.Check = "expect, any order (line " + fmt.Sprint(b.Expect.Line) + ")"
			match = check.SnapshotAnyOrder
		}
		if d, ok := match(b.Expect.Text, out.Stdout); !ok {
			c.Pass, c.Message = false, r.Redact(d)
		}
		br.Checks = append(br.Checks, c)
	}
	for _, a := range asserts {
		hasChecks = true
		c := a.Check(out)
		c.Message = r.Redact(c.Message)
		br.Checks = append(br.Checks, c)
	}
	return br, hasChecks
}

func implicitExit(o check.Output, accept ...int) check.Result {
	if len(accept) == 0 {
		accept = []int{0}
	}
	c := check.Result{Check: "exit 0 (implicit)", Pass: slices.Contains(accept, o.Exit)}
	if len(accept) > 1 {
		c.Check = fmt.Sprintf("exit 0 or %d, from the demo's interrupt (implicit)", accept[1])
	}
	if !c.Pass {
		c.Message = fmt.Sprintf("exit code was %d", o.Exit)
	}
	return c
}

func parseAsserts(b *plan.Block) ([]*check.Assertion, error) {
	var out []*check.Assertion
	for _, s := range b.Asserts {
		a, err := check.ParseAssertion(s)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// SetVerdict records a person's judgement of a step.
func (r *Runner) SetVerdict(id string, pass bool, notes string) {
	res := r.Results[id]
	if pass {
		res.Status, res.Verdict = Passed, "pass"
	} else {
		res.Status, res.Verdict = Failed, "fail"
	}
	res.Notes = r.Redact(notes) // notes reach every report
}

// Skip marks a step skipped.
func (r *Runner) Skip(id, why string) {
	res := r.Results[id]
	res.Status, res.Error = Skipped, why
}

// RunAll runs the demo without stopping, the way `rollator run` does. Steps
// marked excludeFromRunAll are skipped unless included. A failed setup step
// skips the rest; cleanup steps always run.
func (r *Runner) RunAll(ctx context.Context, o Options) *Report {
	start := time.Now()
	setupFailed := false
	for _, st := range r.Order() {
		if st.Kind == plan.KindCleanup {
			continue // RunCleanup, below
		}
		if r.OnStepStart != nil {
			r.OnStepStart(st)
		}
		blocked := r.blockedReason(st)
		switch {
		case setupFailed:
			r.Skip(st.ID, "setup failed")
		case ctx.Err() != nil:
			r.Skip(st.ID, "run interrupted")
		case blocked != "":
			r.Skip(st.ID, blocked)
		case st.ExcludeFromRunAll && !r.included(st, o):
			r.Skip(st.ID, "excludeFromRunAll")
		default:
			res := r.RunStep(ctx, st, o, r.allHooks(st, o))
			if st.Kind == plan.KindSetup && (res.Status == Failed || res.Status == Errored) {
				setupFailed = true
			}
		}
		if r.OnStepDone != nil {
			r.OnStepDone(r.Results[st.ID])
		}
	}
	r.RunCleanup(ctx, o)
	return r.Report(o, start)
}

// Report snapshots the results.
func (r *Runner) Report(o Options, start time.Time) *Report {
	rep := &Report{Plan: r.Plan.Path, Title: r.Plan.Title, Started: start, DurationMS: time.Since(start).Milliseconds(), Strict: o.Strict}
	for _, st := range r.Order() {
		res := r.Results[st.ID]
		rep.Steps = append(rep.Steps, res)
		rep.Summary.add(res.Status)
	}
	return rep
}

func (r *Runner) refreshSecrets(ctx context.Context, s shell.Session) {
	if len(r.Plan.Meta.Redact) == 0 || ctx.Err() != nil || s == nil {
		return
	}
	vals, err := s.Vars(ctx, r.Plan.Meta.Redact)
	if err != nil {
		return
	}
	r.smu.Lock()
	defer r.smu.Unlock()
	for k, v := range vals {
		if v != "" {
			r.secrets[k] = v
		}
	}
}

// Redact masks the current values of the demo's redacted variables.
func (r *Runner) Redact(s string) string {
	r.smu.Lock()
	defer r.smu.Unlock()
	names := make([]string, 0, len(r.secrets))
	for k := range r.secrets {
		names = append(names, k)
	}
	// Longest values first, so a value containing another is masked whole.
	sort.Slice(names, func(i, j int) bool { return len(r.secrets[names[i]]) > len(r.secrets[names[j]]) })
	for _, k := range names {
		if v := r.secrets[k]; len(v) >= 4 {
			s = strings.ReplaceAll(s, v, "[REDACTED:"+k+"]")
		}
	}
	return s
}

func kindName(k plan.Kind) string {
	switch k {
	case plan.KindSetup:
		return "setup"
	case plan.KindCleanup:
		return "cleanup"
	}
	return "step"
}

func (r *Runner) checkpoint(ctx context.Context) {
	if r.Checkpoint == nil {
		return
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	r.Checkpoint(cctx)
}

// RunCleanup runs the demo's cleanup steps that haven't run yet, each with
// its own two minutes, even when ctx is already done (an interrupted run
// still cleans up). If the shell has died, it asks Revive for another.
func (r *Runner) RunCleanup(ctx context.Context, o Options) []*StepResult {
	r.reviving = true
	defer func() { r.reviving = false }()
	var out []*StepResult
	for _, st := range r.Order() {
		r.mu.Lock()
		pending := st.Kind == plan.KindCleanup && r.Results[st.ID].Status == Pending
		r.mu.Unlock()
		if !pending {
			continue
		}
		// Cleanup runs even after a Ctrl-C, with each block's own timeout
		// stopping it: nobody waits on it.
		cctx := context.WithoutCancel(ctx)
		co := o
		co.KeepRunningPastTimeout = false
		if (!r.Shell.Alive() || len(r.Shell.Running()) > 0) && r.Revive != nil {
			if s, err := r.Revive(cctx); err == nil {
				r.replaceSession("", s)
			}
		}
		if r.OnStepStart != nil {
			r.OnStepStart(st)
		}
		res := r.RunStep(cctx, st, co, r.allHooks(st, co))
		if r.OnStepDone != nil {
			r.OnStepDone(res)
		}
		out = append(out, res)
	}
	return out
}

// included reports whether o.Include names the step (see plan.Find).
func (r *Runner) included(st *plan.Step, o Options) bool {
	for _, ref := range o.Include {
		if r.Plan.Find(ref) == st {
			return true
		}
	}
	return false
}

var (
	errTimedOut  = errors.New("timed out")
	errInterrupt = errors.New("the demo's interrupt")
)

// commandName is how a message names a block: its first line, shortened.
func commandName(code string) string {
	l, _, more := strings.Cut(strings.TrimSpace(code), "\n")
	if r := []rune(l); len(r) > 60 {
		l, more = string(r[:57]), true
	}
	if more {
		l += "…"
	}
	return l
}

// stuckMessage says what didn't stop and what to do about it.
func stuckMessage(e *shell.StuckError) string {
	return fmt.Sprintf("Sending %s failed to stop the %s. %s", shell.SignalName(e.Signal), procIDs(e.Procs), nextStep(e.Procs))
}

func procIDs(ps []shell.Proc) string {
	ids := pidList(ps, ", ")
	if len(ps) == 1 {
		return "process (id " + ids + ")"
	}
	return "processes (ids " + ids + ")"
}

func pidList(ps []shell.Proc, sep string) string {
	var s []string
	for _, p := range ps {
		s = append(s, fmt.Sprint(p.PID))
	}
	return strings.Join(s, sep)
}

func nextStep(ps []shell.Proc) string {
	return fmt.Sprintf("Recommended next step: kill %s with 'kill -9 %s'.", map[bool]string{true: "process", false: "processes"}[len(ps) == 1], pidList(ps, " "))
}

// Stuck lists the processes of a command that wouldn't stop and still
// runs, keeping its session busy. A command left running with
// {background=true} is not stuck: that session is busy on purpose.
func (r *Runner) Stuck() []shell.Proc {
	var out []shell.Proc
	if r.sessionStuck("") && r.Shell != nil {
		out = append(out, r.Shell.Running()...)
	}
	for _, name := range r.stuckNames() {
		if name == "" || !r.sessionStuck(name) {
			continue
		}
		if s, err := r.sessionFor(name); err == nil && s != nil {
			out = append(out, s.Running()...)
		}
	}
	return out
}

// Signal sends sig to the block the runner is waiting on.
func (r *Runner) Signal(sig syscall.Signal) error {
	r.namedMu.Lock()
	name := r.active
	r.namedMu.Unlock()
	s, err := r.sessionFor(name)
	if err != nil || s == nil {
		return err
	}
	return s.Signal(sig)
}

// SignalStuck sends sig to every session a command wouldn't leave.
func (r *Runner) SignalStuck(sig syscall.Signal) error {
	if r.sessionStuck("") && r.Shell != nil {
		if err := r.Shell.Signal(sig); err != nil {
			return err
		}
	}
	for _, name := range r.stuckNames() {
		if name == "" || !r.sessionStuck(name) {
			continue
		}
		s, err := r.sessionFor(name)
		if err != nil || s == nil {
			return err
		}
		if err := s.Signal(sig); err != nil {
			return err
		}
	}
	return nil
}

// EachSession calls fn for the default session and every named one that
// has been started. fn must not start or close a session.
func (r *Runner) EachSession(fn func(name string, s shell.Session)) {
	if r.Shell != nil {
		fn("", r.Shell)
	}
	r.namedMu.Lock()
	defer r.namedMu.Unlock()
	for name, s := range r.named {
		fn(name, s)
	}
}

// CloseSessions closes the default session, every named session, and any
// session replaced during cleanup. It returns processes that were still
// running, so the caller can say which survived.
func (r *Runner) CloseSessions() []shell.Proc {
	var left []shell.Proc
	closeOne := func(s shell.Session) {
		if s == nil {
			return
		}
		left = append(left, s.Running()...)
		s.Close()
	}
	closeOne(r.Shell)
	r.namedMu.Lock()
	named := r.named
	retired := r.retired
	r.named = nil
	r.retired = nil
	r.namedMu.Unlock()
	for _, s := range named {
		closeOne(s)
	}
	for _, s := range retired {
		closeOne(s)
	}
	return left
}

// leaveRunning starts a {background=true} block and does not wait. The
// block has no checks: it hasn't finished.
func (r *Runner) leaveRunning(ctx context.Context, b *plan.Block, started func(string)) (*BlockResult, bool) {
	br := &BlockResult{Line: b.Line, Code: r.Redact(b.Code), Session: b.Session, LeftRunning: true, Started: time.Now()}
	sess, err := r.prepareSession(ctx, b.Session)
	if err != nil {
		br.LeftRunning = false
		br.Error = err.Error()
		return br, false
	}
	// The session is about to be busy for the rest of the run, so this is
	// the last chance to remember the variables set earlier in the step.
	if r.Checkpoint != nil && len(sess.Running()) == 0 {
		r.checkpoint(ctx)
	}
	dirCh := make(chan string, 1)
	go func() {
		if d, ok := <-dirCh; ok && started != nil {
			started(d)
		}
	}()
	sr, err := sess.RunBlock(ctx, b.Code, shell.BlockOpts{Started: dirCh, Background: true})
	br.Dir = sr.Dir
	if err != nil {
		br.LeftRunning = false
		var busy *shell.BusyError
		if errors.As(err, &busy) {
			br.Error = r.Redact(err.Error()) + ". " + nextStep(busy.Procs)
		} else {
			br.Error = r.Redact(err.Error())
		}
	}
	return br, false
}

func (r *Runner) prepareSession(ctx context.Context, name string) (shell.Session, error) {
	if r.reviving && name != "" {
		s, _ := r.lookup(name)
		if s == nil || !s.Alive() || len(s.Running()) > 0 {
			if r.ReviveSession != nil {
				if ns, err := r.ReviveSession(ctx, name); err == nil {
					r.replaceSession(name, ns)
					return ns, nil
				}
			}
		}
	}
	return r.sessionFor(name)
}

func (r *Runner) sessionFor(name string) (shell.Session, error) {
	if name == "" || name == "default" {
		return r.Shell, nil
	}
	if s, _ := r.lookup(name); s != nil {
		return s, nil
	}
	if r.OpenSession == nil {
		return nil, fmt.Errorf("session %q: this run has no way to start another shell", name)
	}
	s, err := r.OpenSession(name)
	if err != nil {
		return nil, err
	}
	r.namedMu.Lock()
	defer r.namedMu.Unlock()
	if r.named == nil {
		r.named = map[string]shell.Session{}
	}
	if cur := r.named[name]; cur != nil {
		go s.Close()
		return cur, nil
	}
	r.named[name] = s
	return s, nil
}

// Opened reports a named session that has already been started.
// The default session is Shell, not here.
func (r *Runner) Opened(name string) (shell.Session, bool) { return r.lookup(name) }

func (r *Runner) lookup(name string) (shell.Session, bool) {
	r.namedMu.Lock()
	defer r.namedMu.Unlock()
	s, ok := r.named[name]
	return s, ok
}

func (r *Runner) replaceSession(name string, s shell.Session) {
	r.namedMu.Lock()
	defer r.namedMu.Unlock()
	if r.stuck != nil {
		r.stuck[name] = false
	}
	if name == "" {
		if r.Shell != nil {
			r.retired = append(r.retired, r.Shell)
		}
		r.Shell = s
		return
	}
	if r.named == nil {
		r.named = map[string]shell.Session{}
	}
	if old := r.named[name]; old != nil {
		r.retired = append(r.retired, old)
	}
	r.named[name] = s
}

func (r *Runner) setActive(name string) {
	r.namedMu.Lock()
	r.active = name
	r.namedMu.Unlock()
}

func (r *Runner) markStuck(name string, on bool) {
	r.namedMu.Lock()
	defer r.namedMu.Unlock()
	if r.stuck == nil {
		r.stuck = map[string]bool{}
	}
	r.stuck[name] = on
}

func (r *Runner) sessionStuck(name string) bool {
	r.namedMu.Lock()
	on := r.stuck[name]
	r.namedMu.Unlock()
	if !on {
		return false
	}
	var s shell.Session
	if name == "" {
		s = r.Shell
	} else {
		s, _ = r.lookup(name)
	}
	if s == nil || len(s.Running()) == 0 {
		r.markStuck(name, false)
		return false
	}
	return true
}

func (r *Runner) stuckNames() []string {
	r.namedMu.Lock()
	defer r.namedMu.Unlock()
	var names []string
	for name, on := range r.stuck {
		if on {
			names = append(names, name)
		}
	}
	return names
}

func (r *Runner) blockedReason(st *plan.Step) string {
	for _, b := range st.Blocks {
		if !r.sessionStuck(b.Session) {
			continue
		}
		if b.Session == "" {
			return "the shell is still running a command that wouldn't stop"
		}
		return "session " + b.Session + " is still running a command that wouldn't stop"
	}
	return ""
}

// Countdown says whether to show a running block's "times out in" and
// how long is left. It shows for timeouts of 10s or more, once the larger
// of 5s and a quarter of the timeout is left; past the timeout, 0 is left.
func Countdown(timeout, elapsed time.Duration) (left time.Duration, show bool) {
	if timeout < 10*time.Second {
		return 0, false
	}
	left = max(timeout-elapsed, 0)
	return left, left <= max(5*time.Second, timeout/4)
}

func (r *Runner) allHooks(st *plan.Step, o Options) Hooks {
	if r.OnBlockStart == nil {
		return Hooks{}
	}
	return Hooks{BlockStart: func(i int, _ string) { r.OnBlockStart(st, i, r.BlockTimeout(o, st.Blocks[i])) }}
}

// failed reports whether a block errored or failed a check.
func failed(br *BlockResult) bool {
	return br.Error != "" || slices.ContainsFunc(br.Checks, func(c check.Result) bool { return !c.Pass })
}
