// Package runner runs a plan's steps in a shell session, checks their
// output, and records what happened for reports.
package runner

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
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
	Unchecked Status = "unchecked" // ran and exited 0, but the plan states no checks: a person should look
	Manual    Status = "manual"    // no commands: a person must follow it and give the verdict
)

// Done reports whether a step needs no more attention.
func (s Status) Done() bool { return s == Passed || s == Failed || s == Errored || s == Skipped }

// Options control a run.
type Options struct {
	Strict  bool          // unchecked and manual steps fail the run
	Include []string      // step ids to run despite excludeFromRunAll
	Timeout time.Duration // per block; overrides the plan's
}

// Runner runs one plan in one shell session.
type Runner struct {
	Plan    *plan.Plan
	Shell   shell.Session
	Results map[string]*StepResult

	// Optional: follow RunAll as it goes.
	OnStepStart func(*plan.Step)
	OnStepDone  func(*StepResult)

	// Optional: Checkpoint runs after each step (but cleanup) that ran
	// commands, even an interrupted one, with a live context: it saves the
	// run record's shell snapshot. Revive gives RunCleanup a working shell
	// when the session's has died.
	Checkpoint func(ctx context.Context)
	Revive     func(ctx context.Context) (shell.Session, error)

	mu      sync.Mutex        // guards Results entries being replaced
	smu     sync.Mutex        // guards secrets
	secrets map[string]string // redacted var name -> current value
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

// RunSnippet runs code (say, one command picked out of a block) in the
// session, with redaction but no checks.
func (r *Runner) RunSnippet(ctx context.Context, code string, o Options, started func(dir string)) *BlockResult {
	defer r.checkpoint(ctx)
	br, _ := r.runCheckedBlock(ctx, &plan.Block{Code: code}, o, started)
	br.Checks = nil
	return br
}

func (r *Runner) timeout(o Options) time.Duration {
	if o.Timeout != 0 {
		return o.Timeout
	}
	if d, err := time.ParseDuration(r.Plan.Meta.Timeout); err == nil && r.Plan.Meta.Timeout != "" {
		return d
	}
	return 5 * time.Minute
}

// runCheckedBlock runs one block and its checks. It reports whether the
// block has checks of its own (beyond the implicit exit 0).
func (r *Runner) runCheckedBlock(ctx context.Context, b *plan.Block, o Options, started func(string)) (*BlockResult, bool) {
	br := &BlockResult{Line: b.Line, Code: r.Redact(b.Code)}
	asserts, err := parseAsserts(b)
	if err != nil {
		br.Error = err.Error()
		return br, false
	}
	timeout := r.timeout(o)
	bctx, cancel := context.WithTimeout(ctx, timeout)
	dirCh := make(chan string, 1)
	go func() {
		if d, ok := <-dirCh; ok && started != nil {
			started(d)
		}
	}()
	br.Started = time.Now()
	sr, err := r.runBlock(bctx, b.Code, dirCh)
	br.DurationMS = time.Since(br.Started).Milliseconds()
	cancel()
	br.Dir, br.Exit = sr.Dir, sr.Exit
	if sr.Duration > 0 { // the shell measured it: more exact, and matches its prompt
		br.Started, br.DurationMS = sr.Started, sr.Duration.Milliseconds()
	}
	// Checks see the redacted output, the same as people and reports do.
	r.refreshSecrets(ctx)
	out := check.Output{Stdout: r.Redact(sr.Stdout()), Stderr: r.Redact(sr.Stderr()), Exit: sr.Exit}
	br.Code, br.Stdout, br.Stderr = r.Redact(b.Code), out.Stdout, out.Stderr
	if err != nil {
		if bctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("timed out after %s", timeout)
		}
		br.Error = r.Redact(err.Error())
		return br, false
	}

	if !slices.ContainsFunc(asserts, func(a *check.Assertion) bool { return strings.HasPrefix(a.String(), "exit") }) {
		br.Checks = append(br.Checks, implicitExit(out))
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

func (r *Runner) runBlock(ctx context.Context, code string, dirCh chan<- string) (shell.Result, error) {
	// The session makes the block's dir when Run starts; tell the UI
	// as soon as it exists.
	type started interface {
		RunNotify(ctx context.Context, code string, dir chan<- string) (shell.Result, error)
	}
	if s, ok := r.Shell.(started); ok {
		return s.RunNotify(ctx, code, dirCh)
	}
	defer close(dirCh)
	return r.Shell.Run(ctx, code)
}

func implicitExit(o check.Output) check.Result {
	c := check.Result{Check: "exit 0 (implicit)", Pass: o.Exit == 0}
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
	res.Notes = notes
}

// Skip marks a step skipped.
func (r *Runner) Skip(id, why string) {
	res := r.Results[id]
	res.Status, res.Error = Skipped, why
}

// RunAll runs the plan without stopping, as in CI. Steps marked
// excludeFromRunAll are skipped unless included. A failed setup step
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
		switch {
		case setupFailed:
			r.Skip(st.ID, "setup failed")
		case ctx.Err() != nil:
			r.Skip(st.ID, "run interrupted")
		case st.ExcludeFromRunAll && !r.included(st, o):
			r.Skip(st.ID, "excludeFromRunAll")
		default:
			res := r.RunStep(ctx, st, o, Hooks{})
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

func (r *Runner) refreshSecrets(ctx context.Context) {
	if len(r.Plan.Meta.Redact) == 0 || ctx.Err() != nil {
		return
	}
	vals, err := r.Shell.Vars(ctx, r.Plan.Meta.Redact)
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

// Redact masks the current values of the plan's redacted variables.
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

// RunCleanup runs the plan's cleanup steps that haven't run yet, each with
// its own two minutes, even when ctx is already done (an interrupted run
// still cleans up). If the shell has died, it asks Revive for another.
func (r *Runner) RunCleanup(ctx context.Context, o Options) []*StepResult {
	var out []*StepResult
	for _, st := range r.Order() {
		r.mu.Lock()
		pending := st.Kind == plan.KindCleanup && r.Results[st.ID].Status == Pending
		r.mu.Unlock()
		if !pending {
			continue
		}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		if !r.Shell.Alive() && r.Revive != nil {
			if s, err := r.Revive(cctx); err == nil {
				r.Shell = s
			}
		}
		if r.OnStepStart != nil {
			r.OnStepStart(st)
		}
		res := r.RunStep(cctx, st, o, Hooks{})
		cancel()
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
