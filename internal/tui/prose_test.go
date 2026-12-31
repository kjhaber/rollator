package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const proseSrc = "Use the `store` command.\n\n" +
	"- put a value\n" +
	"- get it back\n\n" +
	"See the [docs](https://example.com/store).\n\n" +
	"### Keep it\n\n" +
	"```\n" +
	"echo hello\n" +
	"```\n"

func TestRenderProseMarkdown(t *testing.T) {
	got := renderProse(proseSrc, 40, false)
	plain := ansi.Strip(got)
	for _, raw := range []string{"`store`", "[docs](https://example.com/store)", "### Keep", "```"} {
		if strings.Contains(plain, raw) {
			t.Errorf("raw markdown %q still visible:\n%s", raw, plain)
		}
	}
	for _, want := range []string{"store", "put a value", "get it back", "docs", "https://example.com/store", "Keep it", "echo hello"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(plain, "•") {
		t.Errorf("list has no marker:\n%s", plain)
	}
	if !strings.Contains(got, "\x1b") {
		t.Errorf("styled prose has no ANSI:\n%s", got)
	}
	bold := renderProse("a **bold** word and *slanted*", 40, false)
	if !strings.Contains(bold, "\x1b[1m") || strings.Contains(ansi.Strip(bold), "**") {
		t.Errorf("bold was not rendered: %q", bold)
	}
	if !strings.Contains(bold, "\x1b[3m") || strings.Contains(ansi.Strip(bold), "*slanted*") {
		t.Errorf("emphasis was not rendered: %q", bold)
	}
	ordered := renderProse("1. first\n2. second", 40, true)
	if !strings.Contains(ordered, "1. first") || !strings.Contains(ordered, "2. second") || strings.Contains(ordered, "%d") {
		t.Errorf("ordered list: %q", ordered)
	}
	for _, line := range strings.Split(got, "\n") {
		if w := lipgloss.Width(line); w > 40 {
			t.Errorf("line width %d > 40: %q", w, line)
		}
	}
}

func TestRenderProsePlainHasNoANSI(t *testing.T) {
	got := renderProse(proseSrc, 40, true)
	if strings.Contains(got, "\x1b") {
		t.Fatalf("plain prose contains ANSI: %q", got)
	}
	if strings.Contains(got, "`store`") || strings.Contains(got, "[docs](") {
		t.Fatalf("plain prose kept raw syntax:\n%s", got)
	}
	if ansi.Strip(renderProse(proseSrc, 40, false)) != got {
		t.Fatal("plain prose is not the styled prose without ANSI")
	}
}

func TestRenderProseNarrowWidth(t *testing.T) {
	const width = 10
	got := renderProse("one two three four five six seven eight nine ten", width, true)
	if got == "" {
		t.Fatal("narrow prose is empty")
	}
	for _, line := range strings.Split(got, "\n") {
		if w := lipgloss.Width(line); w > width {
			t.Fatalf("line width %d > %d: %q", w, width, line)
		}
	}
	// A long URL has no spaces. It still has to stay inside the pane.
	url := "see https://example.com/store/keys/very/long/path/item"
	got = renderProse(url, width, true)
	for _, line := range strings.Split(got, "\n") {
		if w := lipgloss.Width(line); w > width {
			t.Fatalf("unbroken line width %d > %d: %q", w, width, line)
		}
	}
}

func TestRenderProseEmptyAndFailed(t *testing.T) {
	if got := renderProse("  \n\t", 40, false); got != "" {
		t.Fatalf("blank prose = %q", got)
	}
	orig := renderMarkdown
	t.Cleanup(func() { renderMarkdown = orig })
	renderMarkdown = func(string, int, bool) (string, error) {
		return "", fmt.Errorf("boom")
	}
	got := renderProse("Check **port 8080**.", 30, true)
	if !strings.Contains(got, "port 8080") {
		t.Fatalf("error fallback dropped the text: %q", got)
	}
	if !strings.Contains(got, "**") {
		t.Fatalf("error fallback rewrote the source: %q", got)
	}
}

func TestProseCachedPerStepAndWidth(t *testing.T) {
	m := &model{plain: false, proseCache: map[proseKey]string{}}
	src := "Use the `store` command."
	a := m.prose("read", src, 40)
	b := m.prose("read", src, 40)
	if a != b {
		t.Fatalf("cached %q then %q", a, b)
	}
	if m.proseRenders != 1 {
		t.Fatalf("rendered %d times, want 1", m.proseRenders)
	}
	m.prose("read", src, 28)
	m.prose("other", src, 40)
	if m.proseRenders != 3 {
		t.Fatalf("rendered %d times, want 3 (step and width are part of the key)", m.proseRenders)
	}
}
