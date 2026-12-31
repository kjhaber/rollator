package e2e

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The stepper renders a step's Markdown in a real terminal, and a narrow
// window wraps it without shoving the pane separator around.
func TestProseRendersAndWraps(t *testing.T) {
	sentence := "The store keeps each value under its key until you ask for it back again."
	src := "# Demo\n\n## 1. Read\n\nUse the `store` command.\n\n- put a value\n- get it back\n\nSee the [docs](https://example.com/store).\n\n" + sentence + "\n"
	x := start(t, plan(t, src))
	x.waitUI("put a value")
	x.must("resize-window", "-t", x.ui, "-x", "70", "-y", "36")

	x.waitFor("prose to wrap inside the pane", func() bool {
		ui := x.UI()
		if strings.Contains(ui, "`store`") || strings.Contains(ui, "[docs](") {
			return false
		}
		if !strings.Contains(ui, "store") || !strings.Contains(ui, "https://example.com/store") || !strings.Contains(ui, "•") {
			return false
		}
		for _, line := range strings.Split(ui, "\n") {
			if strings.Contains(line, sentence) {
				return false
			}
		}
		return strings.Contains(ui, "The store keeps") && strings.Contains(ui, "back again")
	})

	ui := x.UI()
	col := -1
	for _, line := range strings.Split(ui, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.Contains(line, "──") {
			break
		}
		left, _, ok := strings.Cut(line, "│")
		if !ok {
			t.Fatalf("line has no separator (prose wider than the pane?):\n%s\n──\n%s", line, ui)
		}
		// Display columns, not bytes: the selected row's icon is a
		// multi-byte middle dot, and tmux drops trailing spaces.
		if w := ansi.StringWidth(left); col < 0 {
			col = w
		} else if w != col {
			t.Fatalf("separator column %d then %d:\n%s", col, w, ui)
		}
	}
	if col < 0 {
		t.Fatalf("no pane separator:\n%s", ui)
	}

	// A pending manual step fails the report. Record a pass, then quit.
	x.keys("p")
	x.waitUI("add notes")
	x.keys("Enter")
	x.waitUI("verdict recorded")
	x.keys("q")
	if st := x.exited(); st != 0 {
		t.Errorf("exit %d", st)
	}
	x.noLeftovers()
}
