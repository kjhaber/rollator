// Package tui is rollator's interactive stepper: a step list, the selected
// step's description, commands, checks and output, and keys to run, judge,
// skip, edit and accept.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	"github.com/aymanbagabas/go-osc52/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kjhaber/rollator/internal/browser"
	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/runner"
	"github.com/kjhaber/rollator/internal/shell"
)

type mode int

const (
	modeNormal mode = iota
	modeNotes       // typing notes for a verdict
	modeQuit        // asking whether to run cleanup
	modeHelp        // the Help screen
	modeAbout       // the About screen
)

type model struct {
	r      *runner.Runner
	opts   runner.Options
	start  time.Time
	events chan tea.Msg // progress from the goroutine running a step

	steps []*plan.Step
	intro bool // the Introduction (the prose under the title) is selected, not steps[sel]
	sel   int

	running     string // step id, "" when idle
	cancel      context.CancelFunc
	liveDir     string                // the running block's output files
	liveBlocks  []*runner.BlockResult // the running step's finished blocks
	liveStart   time.Time             // when the running block started
	liveTime    time.Duration         // and its timeout
	skew        time.Duration         // added to the running block's age (tests)
	runLabel    string                // what's running, for the footer
	stopping    bool                  // ctrl+c sent; waiting for it to stop
	queue       []*plan.Step          // run-all: what's left
	quitting    bool                  // running cleanup on the way out
	leaveToMenu bool                  // q returns to a directory menu after the cleanup prompt
	signalled   bool                  // got a signal: quit as soon as the shell is free
	helpTop     int                   // the Help screen's scroll offset
	frame       int                   // the About screen's animation frame

	mode       mode
	notes      textinput.Model
	notesPass  bool
	vp         viewport.Model
	w, h       int
	msg        string
	followTail bool

	copy func(string) error // to the clipboard; tests replace it
	open func(string) error // a URL or file, in the desktop's browser or viewer; tests replace it
	now  func() time.Time   // the clock, for double-clicks; tests replace it

	focus      focus
	cmd        int         // selected command, across the step's blocks
	cmdRun     *cmdResult  // the last single command run
	cmdRunning bool        // the running thing is one command, not the step
	moveOn     bool        // after the running step passes, select the next step needing attention
	cmdMoveOn  bool        // after the running command, pick the next command
	selLine    int         // content line of the selected command, -1 if none
	cmdLines   map[int]int // content line → the command drawn there, for clicks
	lastClick  clickAt     // the last click on a command, for double-clicks

	times         bool       // show when blocks ran and how long they took
	setShellTimes func(bool) // tells the shell pane; tests replace it

	plain        bool                // NO_COLOR: prose has no ANSI color
	proseCache   map[proseKey]string // rendered Markdown, per step, width and source
	proseRenders int                 // cache misses; the view redraws on every tick

	diagram      bool                  // v: draw the demo's diagram above the step
	diagramCache map[diagramKey]string // drawn diagrams, per source, highlight and width
}

type (
	stepDoneMsg struct {
		id  string
		res *runner.StepResult
	}
	blockStartMsg struct {
		dir     string
		timeout time.Duration
	}
	// adjustMsg changes the model from a test.
	adjustMsg    func(*model)
	blockDoneMsg struct {
		i  int
		br *runner.BlockResult
	}
	tickMsg     struct{}
	editDoneMsg struct {
		st   *plan.Step
		path string
		err  error
	}
)

// Run runs the stepper until the person quits, and returns the report.
// With times false, block timings start hidden (t shows them).
// When ctx ends (rollator got SIGINT, SIGTERM or SIGHUP), the stepper
// interrupts any running step and quits, without running cleanup: the
// caller does that, in whatever shell still works.
func Run(ctx context.Context, r *runner.Runner, opts runner.Options, times, leaveToMenu bool) (*runner.Report, error) {
	m := newModel(r, opts)
	m.leaveToMenu = leaveToMenu
	if !times {
		m.times = false
		m.setShellTimes(false)
	}
	// Signals are the caller's: Bubble Tea would just quit on them.
	p := tea.NewProgram(m, tea.WithoutSignalHandler())
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			p.Send(signalMsg{})
		case <-done:
		}
	}()
	if _, err := p.Run(); err != nil {
		return nil, err
	}
	return r.Report(opts, m.start), nil
}

func newModel(r *runner.Runner, opts runner.Options) *model {
	// A person is watching: a timeout fails the block but doesn't stop it.
	opts.KeepRunningPastTimeout = true
	ti := textinput.New()
	ti.Placeholder = "notes (enter to save, esc to cancel)"
	ti.CharLimit = 2000
	m := &model{r: r, opts: opts, start: time.Now(), events: make(chan tea.Msg, 64), steps: r.Order(), notes: ti, vp: viewport.New(viewport.WithWidth(80), viewport.WithHeight(20)), copy: copyToClipboard, open: browser.SystemOpen, now: time.Now, times: true}
	m.setShellTimes = func(on bool) {
		r.EachSession(func(_ string, s shell.Session) {
			ts, ok := s.(interface {
				SetTimes(context.Context, bool) error
			})
			if !ok {
				return
			}
			// In the background: the session runs it after any running block.
			go ts.SetTimes(context.Background(), on)
		})
	}
	m.intro = r.Plan.Intro != ""
	m.msg = m.startMsg()
	m.plain = os.Getenv("NO_COLOR") != ""
	m.proseCache = map[proseKey]string{}
	return m
}

func (m *model) Init() tea.Cmd {
	m.msg = m.startMsg()
	return tea.Batch(tick(), m.listen())
}

// listen delivers the next progress message from a running step.
func (m *model) listen() tea.Cmd { return func() tea.Msg { return <-m.events } }

func tick() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *model) cur() *plan.Step { return m.steps[m.sel] }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.layout()
	case tickMsg:
		if m.mode == modeAbout {
			m.frame++
		}
		if m.running != "" {
			if !m.stopping && m.liveDir != "" {
				m.msg = m.runningMsg()
			}
			m.refresh()
		}
		return m, tick()
	case adjustMsg:
		msg(m)
		m.refresh()
		return m, nil
	case blockStartMsg:
		m.liveDir = msg.dir
		m.liveStart, m.liveTime = time.Now(), msg.timeout
		m.followTail = true
		m.refresh()
		return m, m.listen()
	case blockDoneMsg:
		m.liveBlocks = append(m.liveBlocks, msg.br)
		m.liveDir = ""
		m.refresh()
		return m, m.listen()
	case stepDoneMsg:
		return m, m.stepDone(msg)
	case snapshotMsg:
		msg.reply <- m.render()
		return m, nil
	case signalMsg:
		m.signalled, m.queue = true, nil
		if m.running != "" {
			m.cancel() // quit once the shell is free: stepDone or cmdDone
			m.msg = "stopping…"
			m.refresh()
			return m, nil
		}
		return m, tea.Quit
	case cmdDoneMsg:
		m.cmdDone(msg)
		if m.signalled {
			return m, tea.Quit
		}
		return m, nil
	case editDoneMsg:
		return m, m.editDone(msg)
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.MouseClickMsg:
		return m, m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		m.wheel(msg.Mouse())
	}
	m.refresh()
	return m, nil
}

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	switch m.mode {
	case modeHelp, modeAbout:
		switch k.String() {
		case "?":
			if m.mode == modeAbout {
				m.mode = modeHelp
			} else {
				m.mode = modeNormal
			}
		case "esc", "q":
			m.mode = modeNormal
		case "a":
			if m.mode == modeHelp {
				m.mode, m.frame = modeAbout, walkerWidth // starting fully in view
			}
		case "up", "k":
			m.helpTop--
		case "down", "j":
			m.helpTop++
		case "ctrl+c":
			// Still interrupts (or quits): close the screen and handle it as usual.
			m.mode = modeNormal
			return m.key(k)
		}
		m.refresh()
		return nil
	case modeNotes:
		switch k.String() {
		case "enter":
			m.r.SetVerdict(m.cur().ID, m.notesPass, m.notes.Value())
			m.mode = modeNormal
			m.notes.Blur()
			m.msg = "verdict recorded"
			m.advance()
		case "esc":
			m.mode = modeNormal
			m.notes.Blur()
			m.msg = "cancelled"
		default:
			var cmd tea.Cmd
			m.notes, cmd = m.notes.Update(k)
			return cmd
		}
		m.refresh()
		return nil
	case modeQuit:
		switch k.String() {
		case "y":
			m.mode = modeNormal
			m.quitting = true
			m.queue = m.pendingCleanup()
			return m.next()
		case "n":
			return tea.Quit
		case "esc":
			m.mode = modeNormal
			m.msg = ""
		}
		m.refresh()
		return nil
	}

	if m.running != "" {
		switch k.String() {
		case "ctrl+c", "esc":
			m.queue = nil
			m.cancel()
			m.stopping = true
			m.msg = "interrupting…"
		case "?":
			m.mode, m.helpTop = modeHelp, 0
		case "v":
			m.toggleDiagram()
		case "tab", "!":
			m.focusShell()
		default:
			m.scroll(k)
		}
		m.refresh()
		return nil
	}

	if m.intro {
		switch k.String() {
		case "down", "j", "enter", "n", "shift+enter":
			m.begin()
			m.refresh()
			return nil
		case "a":
			m.begin() // and run on from the first step, below
		case "up", "k":
			m.refresh()
			return nil
		case "p", "f", "s", "u", "e", "c", "o", "r", "R", "right", "l":
			m.msg = "introduction: enter to begin · ?: help"
			m.refresh()
			return nil
		}
	}

	st := m.cur()
	res := m.r.Results[st.ID]
	switch k.String() {
	case "q", "ctrl+c":
		if len(m.pendingCleanup()) > 0 && m.anyRan() {
			m.mode = modeQuit
			if m.leaveToMenu {
				m.msg = "Run cleanup before leaving this demo? y: yes · n: no · esc: stay"
			} else {
				m.msg = "Run cleanup before quitting? y: yes · n: no · esc: stay"
			}
			m.refresh()
			return nil
		}
		return tea.Quit
	case "up", "k":
		if m.focus == focusCmds {
			m.cmd = max(0, m.cmd-1)
		} else if m.sel == 0 && m.r.Plan.Intro != "" && !m.intro {
			m.intro = true
			m.vp.GotoTop()
		} else if m.sel > 0 {
			m.sel--
			m.cmd = 0
			m.vp.GotoTop()
		}
	case "down", "j":
		if m.focus == focusCmds {
			m.cmd = min(len(m.commands(st))-1, m.cmd+1)
		} else if m.sel < len(m.steps)-1 {
			m.sel++
			m.cmd = 0
			m.vp.GotoTop()
		}
	case "right", "l":
		if len(m.commands(st)) == 0 {
			m.msg = "no commands: this is a manual step"
			break
		}
		m.focus = focusCmds
		m.cmd = min(m.cmd, len(m.commands(st))-1)
		m.msg = cmdHint
	case "left", "h", "esc":
		m.focus = focusSteps
		m.msg = ""
	// Lowercase runs and stays, to show the result. n, shift+enter (where
	// the terminal reports it) and R run and move on: to the next step
	// needing attention after a pass, or to the next command.
	case "enter", "n", "shift+enter":
		moveOn := k.String() != "enter"
		if m.focus == focusCmds {
			m.cmdMoveOn = moveOn
			return m.runCommand(st, m.cmd)
		}
		if !st.Automated() {
			m.msg = "manual step: follow it, then p (pass) or f (fail)"
			break
		}
		m.moveOn = moveOn
		return m.run(st)
	case "r", "R":
		if !st.Automated() {
			m.msg = "manual step: follow it, then p (pass) or f (fail)"
			break
		}
		m.moveOn = k.String() == "R"
		return m.run(st)
	case "c":
		m.copyCommands(st)
	case "o":
		m.openPrinted(st)
	case "v":
		m.toggleDiagram()
	case "t":
		m.times = !m.times
		m.setShellTimes(m.times)
		m.msg = map[bool]string{true: "timestamps on", false: "timestamps off"}[m.times]
	case "a":
		m.queue = nil
		m.moveOn = false
		for _, s := range m.steps[m.sel:] {
			if s.Kind == plan.KindCleanup {
				continue
			}
			if !m.r.Results[s.ID].Status.Done() {
				m.queue = append(m.queue, s)
			}
		}
		return m.next()
	case "p", "f":
		m.mode = modeNotes
		m.notesPass = k.String() == "p"
		m.notes.SetValue(res.Notes)
		blink := m.notes.Focus()
		verb := map[bool]string{true: "pass", false: "fail"}[m.notesPass]
		m.msg = verb + ": add notes (optional) ›"
		m.refresh()
		return blink
	case "s":
		m.r.Skip(st.ID, "skipped by reviewer")
		m.advance()
	case "u":
		m.accept(st)
	case "K":
		m.killStuck()
	case "e":
		m.moveOn = false
		if !st.Automated() {
			m.msg = "nothing to edit: this step has no commands"
			break
		}
		return m.edit(st)
	case "tab", "!":
		m.focusShell()
	case "?":
		m.mode, m.helpTop = modeHelp, 0
	default:
		m.scroll(k)
	}
	m.refresh()
	return nil
}

func (m *model) scroll(k tea.KeyPressMsg) {
	m.followTail = false
	switch k.String() {
	case "pgdown", "ctrl+d", " ":
		m.vp.HalfPageDown()
	case "pgup", "ctrl+u":
		m.vp.HalfPageUp()
	case "G", "end":
		m.vp.GotoBottom()
		m.followTail = true
	case "g", "home":
		m.vp.GotoTop()
	}
}

func (m *model) run(st *plan.Step) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.running, m.stopping = st.ID, false
	m.liveDir, m.liveBlocks = "", nil
	m.intro = false
	m.runLabel = "running " + st.Title
	m.msg = m.runLabel + " · ctrl+c: interrupt · tab: shell"
	for i, s := range m.steps {
		if s.ID == st.ID {
			m.sel = i
		}
	}
	m.refresh()
	events, r, opts := m.events, m.r, m.opts
	if st.Kind == plan.KindCleanup {
		opts.KeepRunningPastTimeout = false // on the way out, nobody waits
	}
	return func() tea.Msg {
		defer cancel()
		// Execute, not RunStep: the result is recorded in Update, so the
		// view never reads a result while this goroutine writes it.
		res := r.Execute(ctx, st, opts, runner.Hooks{
			BlockStart: func(i int, d string) { events <- blockStartMsg{d, r.BlockTimeout(opts, st.Blocks[i])} },
			BlockDone:  func(i int, br *runner.BlockResult) { events <- blockDoneMsg{i, br} },
		})
		return stepDoneMsg{st.ID, res}
	}
}

// next runs the queue's head, skipping manual steps by stopping on them.
func (m *model) next() tea.Cmd {
	for len(m.queue) > 0 {
		st := m.queue[0]
		m.queue = m.queue[1:]
		if st.ExcludeFromRunAll && !m.quitting {
			m.r.Skip(st.ID, "excludeFromRunAll")
			continue
		}
		if !st.Automated() {
			m.queue = nil
			m.selectID(st.ID)
			m.msg = "manual step: follow it, then p (pass) or f (fail)"
			m.refresh()
			return nil
		}
		return m.run(st)
	}
	if m.quitting {
		return tea.Quit
	}
	m.refresh()
	return nil
}

func (m *model) stepDone(msg stepDoneMsg) tea.Cmd {
	m.r.Record(msg.res)
	if m.cmdRun != nil && m.cmdRun.step == msg.id {
		m.cmdRun = nil // the whole step's output supersedes it
	}
	m.running, m.liveDir, m.liveBlocks = "", "", nil
	m.refresh()
	if m.signalled {
		return tea.Quit
	}
	switch msg.res.Status {
	case runner.Passed:
		m.msg = "passed"
		if m.moveOn && len(m.queue) == 0 && !m.quitting {
			m.advance()
		}
	case runner.Unchecked:
		m.msg = "no checks in the demo: look at the output, then p (pass) · f (fail) · u (accept output as expect)"
	case runner.Failed:
		m.msg = "failed: tab for the shell · e edit & rerun · u accept output · f record notes"
		if !m.quitting {
			m.queue = nil
		}
	case runner.Errored:
		m.msg = "errored: " + firstErr(msg.res)
		if !m.quitting {
			m.queue = nil
		}
	}
	if s := m.stuckMsg(); s != "" {
		m.msg = s
		m.queue = nil
	}
	m.vp.GotoBottom()
	if st := m.find(msg.id); st != nil && st.Kind == plan.KindSetup && (msg.res.Status == runner.Failed || msg.res.Status == runner.Errored) {
		m.queue = nil
	}
	return m.next()
}

func firstErr(r *runner.StepResult) string {
	for _, b := range r.Blocks {
		if b.Error != "" {
			return b.Error
		}
	}
	return r.Error
}

// advance moves to the next step that still needs attention.
func (m *model) advance() {
	for i := m.sel + 1; i < len(m.steps); i++ {
		if !m.r.Results[m.steps[i].ID].Status.Done() {
			m.sel, m.cmd, m.focus = i, 0, focusSteps
			m.intro = false
			m.vp.GotoTop()
			return
		}
	}
}

// begin leaves the introduction for the first step.
func (m *model) begin() {
	m.intro, m.sel, m.cmd, m.focus = false, 0, 0, focusSteps
	m.msg = m.startMsg()
	m.vp.GotoTop()
}

func (m *model) selectID(id string) {
	for i, s := range m.steps {
		if s.ID == id {
			m.sel = i
			m.intro = false
		}
	}
}

func (m *model) find(id string) *plan.Step {
	for _, s := range m.steps {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (m *model) anyRan() bool {
	for _, s := range m.steps {
		if st := m.r.Results[s.ID].Status; st != runner.Pending && st != runner.Skipped {
			return true
		}
	}
	return false
}

func (m *model) pendingCleanup() []*plan.Step {
	var out []*plan.Step
	for _, s := range m.steps {
		if s.Kind == plan.KindCleanup && m.r.Results[s.ID].Status == runner.Pending {
			out = append(out, s)
		}
	}
	return out
}

// accept writes the last run's stdout into the step's expect block(s) and
// re-reads the demo.
func (m *model) accept(st *plan.Step) {
	res := m.r.Results[st.ID]
	if len(res.Blocks) == 0 {
		m.msg = "run the step first"
		return
	}
	src, err := os.ReadFile(m.r.Plan.Path)
	if err != nil {
		m.msg = err.Error()
		return
	}
	// Later blocks first, so earlier line numbers stay valid.
	for i := len(res.Blocks) - 1; i >= 0; i-- {
		if i >= len(st.Blocks) || res.Blocks[i].Dir == "" {
			continue
		}
		// Use the redacted copy: a secret must never be written into the demo.
		src = plan.AcceptExpect(src, st.Blocks[i], res.Blocks[i].Stdout)
	}
	if err := os.WriteFile(m.r.Plan.Path, src, 0o644); err != nil {
		m.msg = err.Error()
		return
	}
	if err := m.reload(); err != nil {
		m.msg = "wrote the demo, but it no longer parses: " + err.Error()
		return
	}
	m.r.SetVerdict(st.ID, true, "accepted output as expect")
	m.msg = fmt.Sprintf("wrote expect block(s) to %s", filepath.Base(m.r.Plan.Path))
}

func (m *model) reload() error {
	src, err := os.ReadFile(m.r.Plan.Path)
	if err != nil {
		return err
	}
	p, err := plan.Parse(m.r.Plan.Path, src)
	if err != nil {
		return err
	}
	m.r.Plan = p
	for _, s := range p.Steps {
		if _, ok := m.r.Results[s.ID]; !ok {
			m.r.Results[s.ID] = &runner.StepResult{ID: s.ID, Title: s.Title, Line: s.Line, Status: runner.Pending}
		}
	}
	id := m.cur().ID
	m.steps = m.r.Order()
	m.sel = 0
	m.selectID(id)
	return nil
}

const blockSep = "# ──── rollator: next block (keep this line) ────"

// edit opens the step's commands in $EDITOR, then runs the edited copy.
// The demo file is not changed.
func (m *model) edit(st *plan.Step) tea.Cmd {
	f, err := os.CreateTemp("", "rollator-edit-*.sh")
	if err != nil {
		m.msg = err.Error()
		return nil
	}
	var parts []string
	for _, b := range st.Blocks {
		parts = append(parts, strings.TrimRight(b.Code, "\n"))
	}
	fmt.Fprintf(f, "# Edit, save and quit to run. The demo file is not changed.\n%s\n", strings.Join(parts, "\n"+blockSep+"\n"))
	f.Close()
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	c := exec.Command("sh", "-c", editor+` "$1"`, "sh", f.Name())
	return tea.ExecProcess(c, func(err error) tea.Msg { return editDoneMsg{st, f.Name(), err} })
}

func (m *model) editDone(msg editDoneMsg) tea.Cmd {
	defer os.Remove(msg.path)
	if msg.err != nil {
		m.msg = "editor: " + msg.err.Error()
		return nil
	}
	b, err := os.ReadFile(msg.path)
	if err != nil {
		m.msg = err.Error()
		return nil
	}
	text := strings.TrimPrefix(string(b), "# Edit, save and quit to run. The demo file is not changed.\n")
	parts := strings.Split(text, blockSep+"\n")
	if len(parts) != len(msg.st.Blocks) {
		m.msg = fmt.Sprintf("edited copy has %d blocks, the step has %d: not run", len(parts), len(msg.st.Blocks))
		return nil
	}
	cp := *msg.st
	cp.Blocks = nil
	for i, b := range msg.st.Blocks {
		nb := *b
		nb.Code = strings.TrimRight(parts[i], "\n") + "\n"
		cp.Blocks = append(cp.Blocks, &nb)
	}
	return m.run(&cp)
}

// selectedSession is the terminal tab should focus: the picked command's
// block, otherwise the step's first command block, otherwise the default.
func (m *model) selectedSession() string {
	if m.intro {
		return ""
	}
	st := m.cur()
	if st == nil || len(st.Blocks) == 0 {
		return ""
	}
	if m.focus == focusCmds {
		cmds := m.commands(st)
		if m.cmd < len(cmds) {
			return st.Blocks[cmds[m.cmd].block].Session
		}
	}
	return st.Blocks[0].Session
}

func (m *model) focusShell() {
	name := m.selectedSession()
	var s shell.Session
	if name == "" {
		s = m.r.Shell
	} else if opened, ok := m.r.Opened(name); ok {
		s = opened
	}
	if s == nil {
		m.msg = "session " + name + " hasn't started yet"
		return
	}
	t, ok := s.(*shell.Tmux)
	if !ok {
		m.msg = "the shell pane needs tmux (start rollator inside tmux)"
		return
	}
	exec.Command("tmux", "select-pane", "-t", t.Pane).Run()
	if name == "" {
		m.msg = "shell pane focused: the demo's variables are set there"
		return
	}
	m.msg = "session " + name + " focused"
}

// ---- view ----

var (
	dim     = lipgloss.NewStyle().Faint(true)
	bold    = lipgloss.NewStyle().Bold(true)
	selSty  = lipgloss.NewStyle().Reverse(true)
	codeSty = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	errSty  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	okSty   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warnSty = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	rule    = lipgloss.NewStyle().Faint(true)
)

func icon(s runner.Status) string {
	switch s {
	case runner.Passed:
		return okSty.Render("✓")
	case runner.Failed:
		return errSty.Render("✗")
	case runner.Errored:
		return errSty.Render("!")
	case runner.Skipped:
		return dim.Render("-")
	case runner.Unchecked:
		return warnSty.Render("?")
	case runner.Manual:
		return warnSty.Render("☐")
	case runner.Running:
		return warnSty.Render("▶")
	}
	return dim.Render("·")
}

func (m *model) listWidth() int { return max(24, min(42, m.w/3)) }

func (m *model) layout() {
	m.vp.SetWidth(max(20, m.w-m.listWidth()-3))
	m.vp.SetHeight(max(5, m.h-3))
	m.notes.SetWidth(m.w - 4)
}

func (m *model) refresh() {
	if m.w == 0 {
		return
	}
	atBottom := m.vp.AtBottom()
	m.vp.SetContent(m.detail(m.vp.Width()))
	if m.running != "" && !m.cmdRunning && (m.followTail || atBottom) {
		m.vp.GotoBottom()
	}
	// Keep the selected command in view.
	if m.focus == focusCmds && m.selLine >= 0 && (m.selLine < m.vp.YOffset() || m.selLine >= m.vp.YOffset()+m.vp.Height()) {
		m.vp.SetYOffset(max(0, m.selLine-2))
	}
}

// View draws the stepper in the alternate screen.
func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion // clicks and the wheel; shift+drag still selects text in most terminals
	return v
}

// render draws the stepper as a string.
func (m *model) render() string {
	if m.w == 0 {
		return ""
	}
	switch m.mode {
	case modeHelp:
		return m.renderHelp()
	case modeAbout:
		return m.renderAbout()
	}
	lw := m.listWidth()
	var list strings.Builder
	title := trunc(m.r.Plan.Title, lw)
	list.WriteString(bold.Render(title) + "\n\n")
	if m.r.Plan.Intro != "" {
		line := " " + dim.Render("»") + " Introduction"
		if m.intro {
			line = selSty.Render(padRight(" » Introduction", lw))
		}
		list.WriteString(line + "\n")
	}
	for i, s := range m.steps {
		st := m.status(s.ID)
		line := fmt.Sprintf(" %s %s", icon(st), trunc(s.Title, lw-4))
		if i == m.sel && !m.intro {
			line = selSty.Render(padRight(fmt.Sprintf(" %s %s", plainIcon(st), trunc(s.Title, lw-4)), lw))
		}
		list.WriteString(line + "\n")
	}
	list.WriteString("\n" + dim.Render(m.counts()))
	left := lipgloss.NewStyle().Width(lw).Height(m.h - 3).Render(list.String())
	sep := dim.Render(strings.Repeat("│\n", max(0, m.h-3)))
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, " ", sep, " ", m.vp.View())

	footer := dim.Render(trunc(m.msg, m.w))
	if m.mode == modeNotes {
		footer = bold.Render(m.msg) + " " + m.notes.View()
	}
	return body + "\n" + strings.Repeat("─", m.w) + "\n" + footer
}

func plainIcon(s runner.Status) string {
	return map[runner.Status]string{runner.Passed: "✓", runner.Failed: "✗", runner.Errored: "!", runner.Skipped: "-",
		runner.Unchecked: "?", runner.Manual: "☐", runner.Running: "▶"}[s] + strings.Repeat("·", boolInt(s == runner.Pending))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (m *model) counts() string {
	n := map[runner.Status]int{}
	for _, s := range m.steps {
		n[m.r.Results[s.ID].Status]++
	}
	var parts []string
	for _, s := range []runner.Status{runner.Passed, runner.Failed, runner.Errored, runner.Unchecked, runner.Manual, runner.Skipped, runner.Pending} {
		if n[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[s], s))
		}
	}
	return strings.Join(parts, " · ")
}

func (m *model) detail(w int) string {
	m.cmdLines = map[int]int{}
	if m.intro {
		return m.introDetail(w)
	}
	st := m.cur()
	res := m.r.Results[st.ID]
	var b strings.Builder
	head := bold.Render(st.Title) + "  " + icon(m.status(st.ID)) + " " + dim.Render(string(m.status(st.ID)))
	if st.ExcludeFromRunAll {
		head += dim.Render("  (excluded from run-all)")
	}
	b.WriteString(head + "\n")
	b.WriteString(dim.Render(fmt.Sprintf("%s:%d · %s", filepath.Base(m.r.Plan.Path), st.Line, st.ID)) + "\n\n")
	if m.diagram {
		b.WriteString(m.diagramView(st.ShownDiagrams(m.r.Plan), m.here(st), w))
	}
	if st.Description != "" {
		b.WriteString(m.prose(st.ID, st.Description, w) + "\n")
	}
	if res.Verdict != "" || res.Notes != "" {
		b.WriteString("\n" + bold.Render("Reviewer: ") + res.Verdict + " " + res.Notes + "\n")
	}
	cmds := m.commands(st)
	var selCmd *cmdRef
	if m.focus == focusCmds && m.cmd < len(cmds) {
		selCmd = &cmds[m.cmd]
	}
	m.selLine = -1
	for i, blk := range st.Blocks {
		label := fmt.Sprintf("── command (line %d) ", blk.Line)
		pad := max(0, w-22)
		if blk.Session != "" {
			label = fmt.Sprintf("── command (line %d, session %s) ", blk.Line, blk.Session)
			pad = max(0, w-lipgloss.Width(label))
		}
		b.WriteString("\n" + rule.Render(label+strings.Repeat("─", pad)) + "\n")
		top := strings.Count(b.String(), "\n") // each code line is one content line
		for k, c := range cmds {
			if c.block == i {
				for l := c.StartLine; l <= c.EndLine; l++ {
					m.cmdLines[top+l-1] = k
				}
			}
		}
		for j, line := range strings.Split(strings.TrimRight(blk.Code, "\n"), "\n") {
			if selCmd != nil && selCmd.block == i && j+1 >= selCmd.StartLine && j+1 <= selCmd.EndLine {
				if m.selLine < 0 {
					m.selLine = strings.Count(b.String(), "\n")
				}
				b.WriteString(selSty.Render("▸ "+line) + "\n")
				continue
			}
			b.WriteString(codeSty.Render("  "+line) + "\n")
		}
		if r := m.cmdRun; r != nil && r.step == st.ID && r.block == i {
			label := fmt.Sprintf("  ── output of one command, line %d (exit %d); the step's checks didn't run", blk.Line+r.cmd.StartLine, r.br.Exit)
			b.WriteString(rule.Render(label) + m.timing(r.br) + "\n")
			writeOutput(&b, r.br, w)
		} else if m.cmdRunning && selCmd != nil && selCmd.block == i && m.liveDir != "" {
			out, errOut := shell.Live(m.liveDir)
			b.WriteString(rule.Render("  ── output of one command (running…)") + "\n" + m.r.Redact(out))
			if errOut != "" {
				b.WriteString(errSty.Render(m.r.Redact(errOut)))
			}
		}
		if blk.Expect != nil {
			b.WriteString(dim.Render("  expect:") + "\n" + indent(strings.TrimRight(blk.Expect.Text, "\n"), "    ") + "\n")
		}
		if len(blk.Asserts) > 0 {
			b.WriteString(dim.Render("  assert:") + "\n" + indent(strings.Join(blk.Asserts, "\n"), "    ") + "\n")
		}
		// While the step runs, show its finished blocks and the live one;
		// otherwise, its recorded result.
		stepRunning := m.running == st.ID && !m.cmdRunning
		blocks := res.Blocks
		if stepRunning {
			blocks = m.liveBlocks
		}
		var br *runner.BlockResult
		if i < len(blocks) {
			br = blocks[i]
		}
		live := stepRunning && i == len(blocks)
		switch {
		case live && m.liveDir != "":
			out, errOut := shell.Live(m.liveDir)
			b.WriteString(rule.Render("  ── output (running…)") + "\n")
			b.WriteString(m.r.Redact(out))
			if errOut != "" {
				b.WriteString(errSty.Render(m.r.Redact(errOut)))
			}
		case br != nil:
			head := fmt.Sprintf("  ── output (exit %d)", br.Exit)
			if br.LeftRunning {
				head = "  ── output (left running)"
				if br.Session != "" {
					head = "  ── output (left running in " + br.Session + ")"
				}
			} else if len(br.Stuck) > 0 {
				head = "  ── output (still running)"
			}
			b.WriteString(rule.Render(head) + m.timing(br) + "\n")
			writeOutput(&b, br, w)
			for _, c := range br.Checks {
				mark := okSty.Render("  ✓ ")
				if !c.Pass {
					mark = errSty.Render("  ✗ ")
				}
				b.WriteString(mark + c.Check + "\n")
				if !c.Pass && c.Message != "" {
					b.WriteString(indent(wrapTo(strings.TrimRight(c.Message, "\n"), w-6), "      ") + "\n")
				}
			}
			if br.Guidance != "" {
				b.WriteString(warnSty.Render("  ➜ if it fails:") + "\n" + indent(m.prose(st.ID, br.Guidance, max(1, w-6)), "      ") + "\n")
			}
		}
	}
	if !st.Automated() {
		b.WriteString("\n" + warnSty.Render(wrapTo("Manual step: follow the description, then press p (pass) or f (fail).", w)) + "\n")
	}
	return b.String()
}

func indent(s, pre string) string {
	if s == "" {
		return ""
	}
	return pre + strings.ReplaceAll(s, "\n", "\n"+pre)
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 2 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func padRight(s string, n int) string {
	if l := lipgloss.Width(s); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}

// status is what to show for a step: running, else its recorded status.
func (m *model) status(id string) runner.Status {
	if m.running == id {
		return runner.Running
	}
	return m.r.Results[id].Status
}

func writeOutput(b *strings.Builder, br *runner.BlockResult, w int) {
	if br.Stdout != "" {
		b.WriteString(strings.TrimRight(br.Stdout, "\n") + "\n")
	}
	if br.Stderr != "" {
		b.WriteString(errSty.Render(strings.TrimRight(br.Stderr, "\n")) + "\n")
	}
	if br.Error != "" {
		b.WriteString(errSty.Render(indent(wrapTo("error: "+br.Error, w-2), "  ")) + "\n")
	}
}

// ---- single commands ----

type focus int

const (
	focusSteps focus = iota // ↑/↓ move between steps
	focusCmds               // ↑/↓ move between the selected step's commands
)

// cmdRef is one command of a step: which block, and where in it.
type cmdRef struct {
	block int
	plan.Command
}

// commands lists the step's commands across all its blocks.
func (m *model) commands(st *plan.Step) []cmdRef {
	var out []cmdRef
	for i, b := range st.Blocks {
		for _, c := range plan.Commands(b.Code) {
			out = append(out, cmdRef{i, c})
		}
	}
	return out
}

// cmdResult is the last single command run, shown under its block.
type cmdResult struct {
	step  string
	block int
	cmd   plan.Command
	br    *runner.BlockResult
}

type cmdDoneMsg struct{ res *cmdResult }

// cmdHint is the footer with a command picked.
const cmdHint = "↑/↓ pick a command · enter: run it · n: run it, then the next · c: copy it · r/R: run the whole step · ←: back"

// runCommand runs one command of a step in the shared shell. The step's
// checks don't run and its status doesn't change.
func (m *model) runCommand(st *plan.Step, i int) tea.Cmd {
	cmds := m.commands(st)
	if i >= len(cmds) {
		return nil
	}
	c := cmds[i]
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.running, m.cmdRunning, m.liveDir, m.cmdRun, m.stopping = st.ID, true, "", nil, false
	m.runLabel = "running one command"
	m.msg = m.runLabel + " · ctrl+c: interrupt · tab: shell"
	m.refresh()
	events, r, opts := m.events, m.r, m.opts
	from := st.Blocks[c.block]
	return func() tea.Msg {
		defer cancel()
		br := r.RunSnippet(ctx, from, c.Text+"\n", opts, func(d string) { events <- blockStartMsg{d, r.BlockTimeout(opts, from)} })
		return cmdDoneMsg{&cmdResult{step: st.ID, block: c.block, cmd: c.Command, br: br}}
	}
}

func (m *model) cmdDone(msg cmdDoneMsg) {
	m.running, m.cmdRunning, m.liveDir = "", false, ""
	m.cmdRun = msg.res
	if m.cmdMoveOn {
		// Whatever the exit status: the output stays shown under its block.
		m.cmd = min(m.cmd+1, len(m.commands(m.cur()))-1)
		m.cmdMoveOn = false
	}
	if msg.res.br.Error != "" {
		m.msg = "the command errored: " + msg.res.br.Error
	} else {
		m.msg = fmt.Sprintf("ran the selected command (exit %d) · r: run the whole step with its checks", msg.res.br.Exit)
	}
	if s := m.stuckMsg(); s != "" {
		m.msg = s
	}
	m.refresh()
}

// copyCommands copies the selected command, or with the step list in
// focus, all of the step's commands.
func (m *model) copyCommands(st *plan.Step) {
	var text string
	if cmds := m.commands(st); m.focus == focusCmds && m.cmd < len(cmds) {
		text = cmds[m.cmd].Text
	} else {
		var parts []string
		for _, b := range st.Blocks {
			parts = append(parts, strings.TrimRight(b.Code, "\n"))
		}
		text = strings.Join(parts, "\n")
	}
	if text == "" {
		m.msg = "nothing to copy: this step has no commands"
		return
	}
	if err := m.copy(text); err != nil {
		m.msg = "copy failed: " + err.Error()
		return
	}
	n := strings.Count(text, "\n") + 1
	m.msg = fmt.Sprintf("copied %d line%s to the clipboard", n, map[bool]string{true: "", false: "s"}[n == 1])
}

// openPrinted opens the last URL, or path of a file that exists, in what
// the step printed: the single command's output while it's shown under
// its block, else the step's. Say, a screenshot a browser tool saved, or
// the page a step says to browse.
func (m *model) openPrinted(st *plan.Step) {
	var outs []string
	if r := m.cmdRun; r != nil && r.step == st.ID {
		outs = append(outs, r.br.Stdout, r.br.Stderr)
	} else if res := m.r.Results[st.ID]; res != nil {
		for _, b := range res.Blocks {
			outs = append(outs, b.Stdout, b.Stderr)
		}
	}
	target := ""
	for i := len(outs) - 1; i >= 0 && target == ""; i-- {
		target = lastTarget(outs[i])
	}
	if target == "" {
		m.msg = "nothing to open: the step's output has no URL or file path (run it first?)"
		return
	}
	if err := m.open(target); err != nil {
		m.msg = "open failed: " + err.Error()
		return
	}
	m.msg = "opened " + target
}

// lastTarget is the last http(s) URL, or absolute path of a file that
// exists, in text. Quotes, brackets and trailing punctuation around it
// don't count.
func lastTarget(text string) string {
	words := strings.Fields(text)
	for i := len(words) - 1; i >= 0; i-- {
		w := trimTarget(words[i])
		if strings.HasPrefix(w, "http://") || strings.HasPrefix(w, "https://") {
			return w
		}
		if filepath.IsAbs(w) {
			if fi, err := os.Stat(w); err == nil && !fi.IsDir() {
				return w
			}
		}
	}
	return ""
}

// trimTarget takes quotes and punctuation off the ends of a word, keeping
// a closing bracket that closes one inside it: (http://x/a_(b)) is
// http://x/a_(b), and ?t=[REDACTED:TOK] keeps its ].
func trimTarget(w string) string {
	w = strings.TrimLeft(w, "\"'([<{`")
	pairs := map[byte]byte{')': '(', ']': '[', '>': '<', '}': '{'}
	for w != "" {
		c := w[len(w)-1]
		if open, ok := pairs[c]; ok {
			if strings.Count(w, string(open)) >= strings.Count(w, string(c)) {
				break
			}
		} else if !strings.ContainsRune("\"'.,;:!?`", rune(c)) {
			break
		}
		w = w[:len(w)-1]
	}
	return w
}

// copyToClipboard is the default for model.copy: the system clipboard
// (pbcopy, xclip, wl-copy…), else tmux's buffer (which tmux passes on to
// the terminal's clipboard when set-clipboard is on), else OSC 52.
func copyToClipboard(s string) error {
	if err := clipboard.WriteAll(s); err == nil {
		return nil
	}
	if os.Getenv("TMUX") != "" {
		c := exec.Command("tmux", "load-buffer", "-w", "-")
		c.Stdin = strings.NewReader(s)
		if err := c.Run(); err == nil {
			return nil
		}
	}
	if _, err := osc52.New(s).WriteTo(os.Stderr); err != nil {
		return errors.New("no clipboard available")
	}
	return nil
}

// timing is a block's start → end · duration, dim, or "" with timestamps off.
func (m *model) timing(br *runner.BlockResult) string {
	if !m.times || br.Started.IsZero() {
		return ""
	}
	d := time.Duration(br.DurationMS) * time.Millisecond
	end := br.Started.Add(d)
	return dim.Render(fmt.Sprintf("  %s → %s · %s", br.Started.Format("15:04:05"), end.Format("15:04:05"), FormatDuration(d)))
}

// FormatDuration is short and steady: 340ms, 1.2s, 2m03s.
func FormatDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%d.%ds", int(d.Seconds()), int(d/(100*time.Millisecond))%10)
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// snapshotMsg asks for the screen as drawn now. Tests use it: Bubble Tea
// v2 redraws only changed cells, so its output stream doesn't hold whole
// lines to search.
type snapshotMsg struct{ reply chan<- string }

// signalMsg says rollator got a signal (see Run).
type signalMsg struct{}

// runningMsg is the footer while a block runs: what's running, and as its
// timeout nears, a countdown; past it, that the step will fail.
func (m *model) runningMsg() string {
	s := m.runLabel
	elapsed := time.Since(m.liveStart) + m.skew
	switch left, show := runner.Countdown(m.liveTime, elapsed); {
	case elapsed > m.liveTime:
		s += fmt.Sprintf(" · past its %s timeout: it fails when it ends", m.liveTime)
	case show:
		s += fmt.Sprintf(" · times out in %ds", int((left+time.Second-1)/time.Second))
	}
	return s + " · ctrl+c: interrupt · tab: shell"
}

// stuckMsg is the footer while a command that wouldn't stop still runs.
func (m *model) stuckMsg() string {
	ps := m.r.Stuck()
	if len(ps) == 0 {
		return ""
	}
	var ids []string
	for _, p := range ps {
		ids = append(ids, fmt.Sprint(p.PID))
	}
	cmd := trunc(ps[0].Command, 30)
	what := fmt.Sprintf("process %d (%s)", ps[0].PID, cmd)
	if len(ps) > 1 {
		what = fmt.Sprintf("%d processes (%s, …)", len(ps), cmd)
	}
	return fmt.Sprintf("%s still running · K: kill -9 %s · tab: shell", what, strings.Join(ids, " "))
}

// killStuck sends SIGKILL to the command that wouldn't stop: the person
// asked for it with K.
func (m *model) killStuck() {
	ps := m.r.Stuck()
	if len(ps) == 0 {
		m.msg = "nothing is stuck"
		return
	}
	var ids []string
	for _, p := range ps {
		ids = append(ids, fmt.Sprint(p.PID))
	}
	if err := m.r.SignalStuck(syscall.SIGKILL); err != nil {
		m.msg = "kill -9: " + err.Error()
		return
	}
	m.msg = "sent kill -9 to " + strings.Join(ids, " ")
}

// wrapTo wraps text at word boundaries to width columns.
func wrapTo(s string, width int) string {
	if width < 20 {
		width = 20
	}
	return ansi.Wordwrap(s, width, "")
}

// introKey caches the introduction's rendered prose; no step has this id.
const introKey = " introduction"

// introDetail is the title slide: the demo's title and the prose under it.
// It has no status: nothing runs, and a person gives it no verdict.
func (m *model) introDetail(w int) string {
	var b strings.Builder
	b.WriteString(bold.Render("Introduction") + "\n")
	b.WriteString(dim.Render(filepath.Base(m.r.Plan.Path)) + "\n\n")
	if m.diagram {
		b.WriteString(m.diagramView(m.r.Plan.Diagrams, nil, w))
	}
	if t := m.r.Plan.Title; t != "" {
		b.WriteString(bold.Render(wrapTo(t, w)) + "\n\n")
	}
	b.WriteString(m.prose(introKey, m.r.Plan.Intro, w) + "\n")
	if len(m.steps) > 0 {
		b.WriteString("\n" + dim.Render(wrapTo("enter: begin with "+m.steps[0].Title, w)) + "\n")
	}
	return b.String()
}

// startMsg is the footer's hint before anything has run.
func (m *model) startMsg() string {
	s := "enter: run · n: run, then next · a: run until something needs you"
	if m.intro {
		s = "enter: begin · a: run until something needs you"
	}
	if m.leaveToMenu {
		s += " · q: back to demos"
	}
	return s + " · ?: help"
}
