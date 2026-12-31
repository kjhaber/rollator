package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kjhaber/rollator/internal/plan"
)

// Choice is what the directory menu returned: a demo to open, or quit.
type Choice struct {
	Path string // empty when Quit
	Sel  int
	Quit bool
}

// PickDemo runs the menu until the person opens a demo or quits.
// sel is the row to start on; -1 starts on the first demo that can be
// opened. outcomes maps a demo path to its result earlier in this process.
func PickDemo(ctx context.Context, dir string, files []plan.File, outcomes map[string]string, sel int) (Choice, error) {
	m := newMenu(dir, files, outcomes, sel)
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
	final, err := p.Run()
	if err != nil {
		return Choice{Sel: sel, Quit: true}, err
	}
	got := final.(*menuModel)
	return Choice{Path: got.chosen, Sel: got.sel, Quit: got.quit}, nil
}

// menuModel lists the demos in one directory.
type menuModel struct {
	dir      string
	files    []plan.File
	outcomes map[string]string
	sel      int
	w, h     int
	msg      string
	chosen   string
	quit     bool
}

func newMenu(dir string, files []plan.File, outcomes map[string]string, sel int) *menuModel {
	if outcomes == nil {
		outcomes = map[string]string{}
	}
	if len(files) == 0 {
		sel = 0
	} else if sel < 0 || sel >= len(files) {
		sel = 0
		for i, f := range files {
			if openable(f) {
				sel = i
				break
			}
		}
	}
	return &menuModel{dir: dir, files: files, outcomes: outcomes, sel: sel}
}

func openable(f plan.File) bool { return f.Err == nil && f.Steps > 0 }

func (m *menuModel) Init() tea.Cmd { return nil }

func (m *menuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case signalMsg:
		m.quit = true
		return m, tea.Quit
	case snapshotMsg:
		msg.reply <- m.render()
		return m, nil
	}
	return m, nil
}

func (m *menuModel) key(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "q", "ctrl+c":
		m.quit = true
		return tea.Quit
	case "up", "k":
		if m.sel > 0 {
			m.sel--
		}
	case "down", "j":
		if m.sel < len(m.files)-1 {
			m.sel++
		}
	case "enter":
		if len(m.files) == 0 {
			m.msg = "no demos"
			break
		}
		f := m.files[m.sel]
		switch {
		case f.Err != nil:
			m.msg = "not a demo: can't open it"
		case f.Steps == 0:
			m.msg = "no steps"
		default:
			m.chosen = f.Path
			return tea.Quit
		}
	}
	return nil
}

func (m *menuModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m *menuModel) render() string {
	if m.w <= 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	height := max(1, m.h-4)
	if len(m.files) == 0 {
		b.WriteString("No markdown files\n")
	} else {
		start, end := menuWindow(len(m.files), height, m.sel)
		for i := start; i < end; i++ {
			line := trunc(m.row(i), m.w)
			if i == m.sel {
				line = selSty.Render(padRight(line, m.w))
			}
			b.WriteString(line + "\n")
		}
	}
	foot := "enter: open · ↑/↓: choose · q: quit"
	if m.msg != "" {
		foot = m.msg + " · " + foot
	}
	return b.String() + strings.Repeat("─", m.w) + "\n" + dim.Render(trunc(foot, m.w))
}

func (m *menuModel) header() string {
	const label = "Demos"
	room := m.w - len(label) - 2
	if room < 1 {
		return trunc(label, m.w)
	}
	return bold.Render(label) + dim.Render("  "+trunc(m.dir, room))
}

func (m *menuModel) row(i int) string {
	f := m.files[i]
	if f.Err != nil {
		msg := f.Err.Error()
		// Parse errors start with the path. The file name is already on the
		// row, and a temp path would push the reason off a normal terminal.
		if strings.HasPrefix(msg, f.Path) {
			msg = f.Name + strings.TrimPrefix(msg, f.Path)
		}
		return fmt.Sprintf("%s  %s", f.Name, msg)
	}
	title := f.Title
	if title == "" {
		title = "(no title)"
	}
	s := fmt.Sprintf("%s  %s  %s", f.Name, title, f.StepsLabel())
	if o := m.outcomes[f.Path]; o != "" {
		s += "  " + o
	}
	return s
}

// menuWindow is the slice of rows that fit, keeping sel on screen.
func menuWindow(n, height, sel int) (start, end int) {
	if height < 1 {
		height = 1
	}
	if n <= height {
		return 0, n
	}
	start = sel - height/2
	if start < 0 {
		start = 0
	}
	if start+height > n {
		start = n - height
	}
	return start, start + height
}
