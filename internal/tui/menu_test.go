package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/kjhaber/rollator/internal/plan"
)

type menuHarness struct {
	t  *testing.T
	tm *teatest.TestModel
}

func startMenu(t *testing.T, files []plan.File, outcomes map[string]string, sel int, w, h int) *menuHarness {
	t.Helper()
	m := newMenu("demos", files, outcomes, sel)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(w, h))
	return &menuHarness{t: t, tm: tm}
}

func (h *menuHarness) snapshot() (string, bool) {
	h.t.Helper()
	reply := make(chan string, 1)
	h.tm.Send(snapshotMsg{reply})
	select {
	case s := <-reply:
		return ansi.Strip(s), true
	case <-time.After(time.Second):
		return "", false
	}
}

func (h *menuHarness) wait(text string) string {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		if s, ok := h.snapshot(); ok {
			last = s
			if strings.Contains(s, text) {
				return s
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %q; screen:\n%s", text, last)
	return last
}

func (h *menuHarness) key(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		switch k {
		case "enter":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		case "esc":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
		case "up":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyUp})
		case "down":
			h.tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
		case "ctrl+c":
			h.tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		default:
			h.tm.Send(tea.KeyPressMsg{Code: []rune(k)[0], Text: k})
		}
	}
}

func (h *menuHarness) final() *menuModel {
	h.t.Helper()
	return h.tm.FinalModel(h.t, teatest.WithFinalTimeout(5*time.Second)).(*menuModel)
}

func sampleDemos() []plan.File {
	return []plan.File{
		{Name: "alpha.md", Path: "/demos/alpha.md", Title: "Alpha", Steps: 2},
		{Name: "bad.md", Path: "/demos/bad.md", Err: fmt.Errorf("bad.md:3: assert block has no command block before it")},
		{Name: "beta.md", Path: "/demos/beta.md", Title: "Beta", Steps: 1},
		{Name: "empty.md", Path: "/demos/empty.md", Title: "Empty", Steps: 0},
	}
}

func TestMenuShowsTitleFileNameStepCountAndOutcome(t *testing.T) {
	h := startMenu(t, sampleDemos(), map[string]string{"/demos/alpha.md": "OK · 2 passed"}, -1, 80, 20)
	s := h.wait("Alpha")
	for _, text := range []string{"alpha.md", "2 steps", "OK · 2 passed", "beta.md", "Beta", "1 step", "bad.md", "assert block has no command block before it", "empty.md", "enter: open"} {
		if !strings.Contains(s, text) {
			t.Errorf("screen missing %q:\n%s", text, s)
		}
	}
}

func TestMenuDoesNotOpenAParseErrorOrEmptyDemo(t *testing.T) {
	h := startMenu(t, sampleDemos(), nil, 0, 80, 20)
	h.wait("Alpha")
	h.key("down")
	h.wait("assert block has no command block before it")
	h.key("enter")
	s := h.wait("not a demo")
	if strings.Contains(s, "running") {
		t.Fatalf("opening a broken file started a demo:\n%s", s)
	}
	h.key("down", "down") // beta, then empty
	h.wait("Empty")
	h.key("enter")
	h.wait("no steps")
}

func TestMenuEnterReturnsTheDemoPath(t *testing.T) {
	// -1 asks for the first demo that can be opened, skipping a leading error.
	files := []plan.File{
		{Name: "bad.md", Path: "/demos/bad.md", Err: fmt.Errorf("bad.md:1: no")},
		{Name: "beta.md", Path: "/demos/beta.md", Title: "Beta", Steps: 4},
	}
	h := startMenu(t, files, nil, -1, 80, 16)
	h.wait("Beta")
	h.key("enter")
	fm := h.final()
	if fm.quit {
		t.Fatal("enter quit the menu")
	}
	if fm.chosen != "/demos/beta.md" {
		t.Fatalf("chosen = %q", fm.chosen)
	}
}

func TestMenuQuit(t *testing.T) {
	for _, key := range []string{"q", "ctrl+c"} {
		t.Run(key, func(t *testing.T) {
			h := startMenu(t, sampleDemos(), nil, 0, 80, 16)
			h.wait("Alpha")
			h.key(key)
			fm := h.final()
			if !fm.quit || fm.chosen != "" {
				t.Fatalf("quit=%v chosen=%q", fm.quit, fm.chosen)
			}
		})
	}
}

func TestMenuEmptyDirectory(t *testing.T) {
	h := startMenu(t, nil, nil, 0, 80, 12)
	h.wait("No markdown files")
	h.key("enter")
	h.wait("no demos")
	h.key("q")
	if fm := h.final(); !fm.quit {
		t.Fatal("q did not quit an empty menu")
	}
}

func TestMenuSignalQuits(t *testing.T) {
	h := startMenu(t, sampleDemos(), nil, 0, 80, 16)
	h.wait("Alpha")
	h.tm.Send(signalMsg{})
	fm := h.final()
	if !fm.quit || fm.chosen != "" {
		t.Fatalf("quit=%v chosen=%q", fm.quit, fm.chosen)
	}
}

func TestMenuScrollsLongList(t *testing.T) {
	var files []plan.File
	for i := 0; i < 20; i++ {
		files = append(files, plan.File{Name: fmt.Sprintf("f%02d.md", i), Path: fmt.Sprintf("/d/f%02d.md", i), Title: fmt.Sprintf("T%02d", i), Steps: 1})
	}
	h := startMenu(t, files, nil, 0, 40, 10)
	s := h.wait("T00")
	if strings.Contains(s, "T19") {
		t.Fatalf("the last demo is on screen before scrolling:\n%s", s)
	}
	for i := 0; i < 19; i++ {
		h.key("down")
	}
	s = h.wait("T19")
	if strings.Contains(s, "T00") {
		t.Fatalf("the first demo stayed on screen with the last selected:\n%s", s)
	}
}
