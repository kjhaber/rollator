package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kjhaber/rollator/internal/diagram"
	"github.com/kjhaber/rollator/internal/plan"
)

// hereSty marks the nodes the selected step works on. Bold carries it
// where colour can't (NO_COLOR); the caption names them as well.
var hereSty = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("5"))

type diagramKey struct {
	src, here string
	width     int
}

// hasDiagram reports whether the demo, or any of its steps, has one.
func (m *model) hasDiagram() bool {
	if len(m.r.Plan.Diagrams) > 0 {
		return true
	}
	for _, s := range m.steps {
		if len(s.Diagrams) > 0 {
			return true
		}
	}
	return false
}

func (m *model) toggleDiagram() {
	if !m.hasDiagram() {
		m.msg = "no diagram: add a ```mermaid fence to the introduction, or to a step"
		return
	}
	m.diagram = !m.diagram
	m.msg = map[bool]string{true: "diagram shown · v hides it", false: "diagram hidden · v shows it"}[m.diagram]
}

// here is what the selected step works on: the picked command's block's
// nodes, else every block's.
func (m *model) here(st *plan.Step) []string {
	if m.focus == focusCmds {
		if cmds := m.commands(st); m.cmd < len(cmds) {
			if h := st.Blocks[cmds[m.cmd].block].Highlight; len(h) > 0 {
				return h
			}
		}
	}
	return st.Highlight()
}

// diagramView draws diagrams at width, the nodes in here marked, then a
// caption naming them. A diagram that doesn't draw says why, in its place.
func (m *model) diagramView(ds []plan.Diagram, here []string, w int) string {
	if len(ds) == 0 {
		return ""
	}
	var b strings.Builder
	for _, d := range ds {
		b.WriteString(m.drawDiagram(d, here, w) + "\n\n")
	}
	if len(here) > 0 {
		b.WriteString(hereSty.Render("▸") + dim.Render(" here: "+strings.Join(here, ", ")) + "\n\n")
	}
	return b.String()
}

func (m *model) drawDiagram(d plan.Diagram, here []string, w int) string {
	if m.diagramCache == nil {
		m.diagramCache = map[diagramKey]string{}
	}
	key := diagramKey{d.Source, strings.Join(here, ","), w}
	if s, ok := m.diagramCache[key]; ok {
		return s
	}
	out, err := diagram.Render(d.Source, here, w, func(s string) string { return hereSty.Render(s) })
	if err != nil {
		out = warnSty.Render(wrapTo(fmt.Sprintf("The diagram at line %d didn't draw: %v", d.Line, err), w))
	} else {
		// A layout the library couldn't fit is cut, not wrapped into a tangle.
		lines := strings.Split(out, "\n")
		for i, l := range lines {
			lines[i] = ansi.Truncate(l, w, "…")
		}
		out = strings.Join(lines, "\n")
	}
	m.diagramCache[key] = out
	return out
}
