package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// doubleClick is how close two clicks on one command must be to run it.
const doubleClick = 500 * time.Millisecond

// clickAt is a click on a command: which step and command, and when.
type clickAt struct {
	step string
	cmd  int
	at   time.Time
}

// click handles the left button: in the step list it selects the
// Introduction or a step, as ↑/↓ would; on a command in the detail it picks
// that command, as → and ↑/↓ would, and a second click on it soon after
// runs it, as enter would. Clicks do nothing while something runs, or over
// Help, About, the notes prompt or the cleanup question.
func (m *model) click(ms tea.Mouse) tea.Cmd {
	if ms.Button != tea.MouseLeft || m.mode != modeNormal || m.running != "" {
		return nil
	}
	lw := m.listWidth()
	switch {
	case ms.X < lw:
		m.lastClick = clickAt{}
		m.clickList(ms.Y)
	case ms.X >= lw+3 && ms.Y < m.vp.Height():
		if cmd := m.clickDetail(ms.Y + m.vp.YOffset()); cmd != nil {
			return cmd
		}
	}
	m.refresh()
	return nil
}

// clickList selects the list row at screen row y: below the title and a
// blank line, the Introduction (when there is one), then the steps.
func (m *model) clickList(y int) {
	row := y - 2
	if m.r.Plan.Intro != "" {
		if row == 0 {
			if !m.intro {
				m.intro, m.cmd, m.focus = true, 0, focusSteps
				m.msg = m.startMsg()
				m.vp.GotoTop()
			}
			return
		}
		row--
	}
	if row < 0 || row >= len(m.steps) {
		return
	}
	if m.intro {
		m.begin()
	}
	if row != m.sel {
		m.sel, m.cmd = row, 0
		m.vp.GotoTop()
	}
	if m.focus == focusCmds {
		m.focus, m.msg = focusSteps, ""
	}
}

// clickDetail picks the command drawn on content line, if any, and runs it
// when this is the second click on it in time.
func (m *model) clickDetail(line int) tea.Cmd {
	k, ok := m.cmdLines[line]
	if !ok || m.intro {
		m.lastClick = clickAt{}
		return nil
	}
	st, now := m.cur(), m.now()
	prev := m.lastClick
	m.focus, m.cmd = focusCmds, k
	m.msg = cmdHint
	if prev.step == st.ID && prev.cmd == k && !prev.at.IsZero() && now.Sub(prev.at) <= doubleClick {
		m.lastClick = clickAt{}
		m.cmdMoveOn = false
		return m.runCommand(st, k)
	}
	m.lastClick = clickAt{st.ID, k, now}
	return nil
}

// wheel scrolls the detail, or the Help screen, three lines a notch.
func (m *model) wheel(ms tea.Mouse) {
	n := 0
	switch ms.Button {
	case tea.MouseWheelUp:
		n = -3
	case tea.MouseWheelDown:
		n = 3
	default:
		return
	}
	switch m.mode {
	case modeHelp:
		m.helpTop += n
	case modeNormal, modeNotes, modeQuit:
		m.followTail = false
		if n < 0 {
			m.vp.ScrollUp(-n)
		} else {
			m.vp.ScrollDown(n)
		}
	}
}
