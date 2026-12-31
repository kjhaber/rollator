// Package diagram draws a demo's mermaid fences as box-drawing text for
// the stepper, with the nodes a step works on marked.
//
// The drawing is mermaid-ascii's. Its "html" style wraps each coloured
// character in a span, which is how the marked cells are found: the
// highlight is a class with a colour of its own, and every other colour
// (a demo's own classDef) is dropped, so the stepper styles the drawing
// the same way everywhere, NO_COLOR included.
package diagram

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	mdiagram "github.com/AlexanderGrooff/mermaid-ascii/pkg/diagram"
	"github.com/AlexanderGrooff/mermaid-ascii/pkg/render"
)

const (
	hereClass = "rollatorHere"
	hereColor = "#a11a5c" // only ever seen here: it marks the highlighted cells
)

// Render draws a mermaid diagram as text, fitted to width where the layout
// allows. In a flowchart, the nodes named in here get their label and box
// passed through mark (nil leaves them plain); other kinds of diagram
// take no highlight.
func Render(src string, here []string, width int, mark func(string) string) (out string, err error) {
	if strings.TrimSpace(src) == "" {
		return "", errors.New("the diagram is empty")
	}
	if len(here) > 0 && isFlowchart(src) {
		var b strings.Builder
		b.WriteString(strings.TrimRight(src, "\n") + "\nclassDef " + hereClass + " color:" + hereColor + "\n")
		for _, n := range here {
			b.WriteString(n + ":::" + hereClass + "\n")
		}
		src = b.String()
	}
	defer func() {
		// A layout bug in the library must not take the stepper down.
		if r := recover(); r != nil {
			out, err = "", fmt.Errorf("the diagram didn't lay out: %v", r)
		}
	}()
	// The library's own fitting (MaxWidth) measures the markup too, and
	// squeezes nodes until edges run over labels. So: draw with room between
	// nodes, and if that's wider than the pane, try a little less room.
	g, err := draw(src, 5)
	if err != nil {
		return "", err
	}
	if width > 0 && g.width() > width {
		if tight, err := draw(src, 3); err == nil && tight.width() < g.width() {
			g = tight
		}
	}
	g.markBoxes()
	return g.String(mark), nil
}

// draw lays the diagram out with gapX columns between nodes.
func draw(src string, gapX int) (*grid, error) {
	cfg := mdiagram.DefaultConfig()
	cfg.StyleType = "html"
	// Boxes without blank rows inside: a pane is short. Fewer than 3
	// columns, or 4 rows, between nodes and edges get routed over labels.
	cfg.BoxBorderPadding = 0
	cfg.PaddingBetweenX = gapX
	cfg.PaddingBetweenY = 4
	drawn, err := render.RenderDiagram(src, cfg)
	if err != nil {
		return nil, err
	}
	return decode(drawn), nil
}

// width is the widest row, trailing spaces left out.
func (g *grid) width() int {
	w := 0
	for _, row := range g.cells {
		n := len(row)
		for n > 0 && row[n-1] == ' ' {
			n--
		}
		w = max(w, n)
	}
	return w
}

// isFlowchart reports whether src is a graph or flowchart, the kinds whose
// nodes take a class.
func isFlowchart(src string) bool {
	rest, _ := mdiagram.StripFrontmatter(src)
	for _, l := range strings.Split(rest, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "%%") {
			continue
		}
		return strings.HasPrefix(l, "graph") || strings.HasPrefix(l, "flowchart")
	}
	return false
}

// grid is the drawing, a rune per cell, and which cells are marked.
type grid struct {
	cells  [][]rune
	marked [][]bool
}

var spanRe = regexp.MustCompile(`<span style='color: ([^']*)'>(.*?)</span>`)

func decode(drawn string) *grid {
	g := &grid{}
	for _, line := range strings.Split(strings.TrimRight(drawn, "\n"), "\n") {
		var cells []rune
		var marked []bool
		add := func(s string, m bool) {
			for _, r := range s {
				cells = append(cells, r)
				marked = append(marked, m)
			}
		}
		at := 0
		for _, sm := range spanRe.FindAllStringSubmatchIndex(line, -1) {
			add(line[at:sm[0]], false)
			add(line[sm[4]:sm[5]], strings.EqualFold(line[sm[2]:sm[3]], hereColor))
			at = sm[1]
		}
		add(line[at:], false)
		g.cells = append(g.cells, cells)
		g.marked = append(g.marked, marked)
	}
	return g
}

func (g *grid) at(y, x int) rune {
	if y < 0 || y >= len(g.cells) || x < 0 || x >= len(g.cells[y]) {
		return 0
	}
	return g.cells[y][x]
}

func isSide(r rune) bool { return strings.ContainsRune("│├┤┼", r) }

// markBoxes marks the box around each marked label: scan out along the
// label's row to the box's sides, then along the left side to its corners.
func (g *grid) markBoxes() {
	type box struct{ y0, x0, y1, x1 int }
	done := map[box]bool{}
	for y := range g.cells {
		for x := range g.cells[y] {
			if !g.marked[y][x] || isSide(g.cells[y][x]) {
				continue
			}
			x0, x1 := x, x
			for x0 >= 0 && !isSide(g.at(y, x0)) {
				x0--
			}
			for x1 < len(g.cells[y]) && !isSide(g.at(y, x1)) {
				x1++
			}
			y0, y1 := y, y
			for isSide(g.at(y0, x0)) {
				y0--
			}
			for isSide(g.at(y1, x0)) {
				y1++
			}
			if g.at(y0, x0) != '┌' || g.at(y1, x0) != '└' || x1 >= len(g.cells[y]) {
				continue // not inside a box we can see: leave just the label
			}
			b := box{y0, x0, y1, x1}
			if done[b] {
				continue
			}
			done[b] = true
			for cx := x0; cx <= x1; cx++ {
				g.set(y0, cx)
				g.set(y1, cx)
			}
			for cy := y0; cy <= y1; cy++ {
				g.set(cy, x0)
				g.set(cy, x1)
			}
		}
	}
}

func (g *grid) set(y, x int) {
	if g.at(y, x) != 0 {
		g.marked[y][x] = true
	}
}

// String draws the grid, passing each run of marked cells through mark,
// without trailing spaces or blank lines.
func (g *grid) String(mark func(string) string) string {
	if mark == nil {
		mark = func(s string) string { return s }
	}
	var lines []string
	for y, row := range g.cells {
		end := len(row)
		for end > 0 && row[end-1] == ' ' && !g.marked[y][end-1] {
			end--
		}
		var b strings.Builder
		for x := 0; x < end; {
			m := g.marked[y][x]
			start := x
			for x < end && g.marked[y][x] == m {
				x++
			}
			if run := string(row[start:x]); m {
				b.WriteString(mark(run))
			} else {
				b.WriteString(run)
			}
		}
		lines = append(lines, b.String())
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
