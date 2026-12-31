package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kjhaber/rollator/internal/runner"
)

// at is where text first appears on the screen, in cells, waiting for it.
// With right set, only the detail pane counts.
func (h *harness) at(text string, right bool) (x, y int) {
	h.t.Helper()
	found := false
	h.waitFor(text, func(s string) bool {
		for i, line := range strings.Split(s, "\n") {
			from, to := 0, len(line)
			if j := strings.Index(line, "│"); j >= 0 {
				if right {
					from = j
				} else {
					to = j
				}
			} else if right {
				continue
			}
			if k := strings.Index(line[from:to], text); k >= 0 {
				x, y, found = ansi.StringWidth(line[:from+k]), i, true
				return true
			}
		}
		return false
	})
	if !found {
		h.t.Fatalf("%q not on the screen", text)
	}
	return x, y
}

// click presses the left button on text's first cell.
func (h *harness) click(text string, right bool) {
	h.t.Helper()
	x, y := h.at(text, right)
	h.tm.Send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	h.tm.Send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func TestViewEnablesMouse(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	m := h.quit()
	if got := m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Fatalf("mouse mode %v, want cell motion", got)
	}
}

func TestClickSelectsStep(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	h.click("2. Look", false)
	h.wait("Check it by eye.")
	h.click("Setup", false)
	h.wait("X=hello")
	h.click("1. Greets", false)
	h.wait("expect:")
	m := h.quit()
	if m.sel != 1 || m.intro {
		t.Fatalf("sel %d intro %v, want step 1", m.sel, m.intro)
	}
}

func TestClickSelectsIntroduction(t *testing.T) {
	src := "# Demo\n\nWhat this shows.\n\n## 1. One\n\n```sh\necho one\n```\n"
	h := start(t, src)
	h.wait("enter: begin")
	h.click("1. One", false)
	h.wait("echo one")
	h.click("Introduction", false)
	h.wait("enter: begin with 1. One")
	m := h.quit()
	if !m.intro {
		t.Fatal("clicking Introduction didn't select it")
	}
}

// A click on a command picks it; on a comment, nothing changes; on a
// continuation line, the whole command it belongs to. A click in the step
// list goes back to it.
func TestClickPicksCommand(t *testing.T) {
	var copied []string
	h := startWith(t, multi, func(m *model) {
		m.copy = func(s string) error { copied = append(copied, s); return nil }
	})
	h.wait("enter: run")
	h.click("X=changed", true)
	h.wait("▸ X=changed")
	h.key("c")
	h.wait("copied 1 line")
	h.click("# a comment", true)
	h.key("c")
	h.wait("copied 1 line")
	h.click("  b", true)
	h.wait("▸   b")
	h.key("c")
	h.wait("copied 2 lines")
	h.click("1. Several commands", false)
	h.waitFor("no command picked", func(s string) bool { return !strings.Contains(s, "▸") })
	h.key("c")
	h.wait("copied 6 lines")
	m := h.quit()
	want := []string{"X=changed", "X=changed", "printf '%s\\n' a \\\n  b"}
	if len(copied) != 4 {
		t.Fatalf("copied %q", copied)
	}
	for i := range want {
		if copied[i] != want[i] {
			t.Errorf("copy %d = %q, want %q", i, copied[i], want[i])
		}
	}
	if m.focus != focusSteps {
		t.Errorf("focus %v after clicking the step list", m.focus)
	}
}

func TestDoubleClickRunsCommand(t *testing.T) {
	h := start(t, multi)
	h.wait("enter: run")
	h.click("X=changed", true)
	h.click("X=changed", true)
	h.wait("ran the selected command")
	h.click("echo \"x=$X\"", true)
	h.click("echo \"x=$X\"", true)
	h.wait("x=changed")
	m := h.quit()
	if s := h.status(m, "several"); s != runner.Pending {
		t.Fatalf("a double-click changed the step's status to %s", s)
	}
}

// Two clicks far apart in time, or on different commands, only pick.
func TestSlowOrSeparateClicksDontRun(t *testing.T) {
	h := start(t, multi)
	h.wait("enter: run")
	h.click("echo one", true)
	h.tm.Send(adjustMsg(func(m *model) {
		later := time.Now().Add(time.Second)
		m.now = func() time.Time { return later }
	}))
	h.click("echo one", true)
	h.click("X=changed", true)
	h.wait("▸ X=changed")
	h.key("t") // something to wait on, after the clicks
	h.wait("timestamps off")
	m := h.quit()
	if m.cmdRun != nil {
		t.Fatalf("clicks ran %q", m.cmdRun.cmd.Text)
	}
}

func TestClicksIgnoredInHelp(t *testing.T) {
	h := start(t, basic)
	h.wait("enter: run")
	x, y := h.at("2. Look", false)
	h.key("?")
	h.wait("about rollator")
	h.tm.Send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	h.key("?")
	h.wait("1. Greets")
	m := h.quit()
	if m.sel != 0 {
		t.Fatalf("a click in Help selected step %d", m.sel)
	}
}

func TestWheelScrollsDetail(t *testing.T) {
	src := "# Demo\n\n## 1. Long\n\n" + strings.Repeat("A line of prose.\n\n", 60) + "```sh\necho end\n```\n"
	h := start(t, src)
	h.wait("enter: run")
	x, y := h.at("A line of prose.", true)
	for range 5 {
		h.tm.Send(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	}
	h.waitFor("the detail to scroll", func(s string) bool { return !strings.Contains(s, "plan.md:3") })
	for range 5 {
		h.tm.Send(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelUp})
	}
	h.wait("plan.md:3")
	h.quit()
}
