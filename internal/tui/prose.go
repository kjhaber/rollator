package tui

import (
	"strings"

	glamour "charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// proseKey identifies one rendered piece of a step's prose. The view
// redraws on every tick while a step runs, so the rendered text is cached
// for the step, the width and the source.
type proseKey struct {
	step  string
	width int
	src   string
	plain bool
}

// renderMarkdown turns Markdown into terminal text at width columns.
// Tests replace it to cover a renderer that fails.
var renderMarkdown = renderMarkdownGlamour

func on(v bool) *bool { return &v }

func color(v string) *string { return &v }

func cols(v uint) *uint { return &v }

// proseStyle is a compact stylesheet: no document margin, so the detail
// pane keeps the room it has. Colors match the stepper's own (code is
// cyan). NO_COLOR strips the result afterwards, so the words stay put.
func proseStyle() gansi.StyleConfig {
	return gansi.StyleConfig{
		Document:    gansi.StyleBlock{Margin: cols(0)},
		List:        gansi.StyleList{LevelIndent: 2},
		Item:        gansi.StylePrimitive{BlockPrefix: "• "},
		Enumeration: gansi.StylePrimitive{BlockPrefix: ". "},
		Strong:      gansi.StylePrimitive{Bold: on(true)},
		Emph:        gansi.StylePrimitive{Italic: on(true)},
		Code: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{
			Color: color("6"),
		}},
		CodeBlock: gansi.StyleCodeBlock{
			StyleBlock: gansi.StyleBlock{
				Margin: cols(0),
				Indent: cols(2),
				StylePrimitive: gansi.StylePrimitive{
					Color: color("6"),
				},
			},
		},
		LinkText: gansi.StylePrimitive{Underline: on(true)},
		Link:     gansi.StylePrimitive{Faint: on(true)},
		Heading: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{
			Bold: on(true),
		}},
		H1: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: on(true)}},
		H2: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: on(true)}},
		H3: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: on(true)}},
		H4: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: on(true)}},
		H5: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: on(true)}},
		H6: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Bold: on(true)}},
	}
}

func renderMarkdownGlamour(src string, width int, plain bool) (string, error) {
	if width < 1 {
		width = 1
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(proseStyle()),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return "", err
	}
	out, err := r.Render(src)
	if err != nil {
		return "", err
	}
	out = strings.Trim(out, "\n")
	out = fitProse(out, width)
	if plain {
		// Same words as the styled render, with no color and no hyperlink
		// sequences. Bold and italic go too: NO_COLOR means a plain pane.
		out = ansi.Strip(out)
	}
	return out, nil
}

// fitProse breaks any line glamour left wider than width (a long URL, a
// code span). Wrapping is ANSI-aware, so a styled line and its plain
// twin break in the same place.
func fitProse(s string, width int) string {
	if s == "" || width < 1 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if lipgloss.Width(line) > width {
			// "/" so a long URL breaks on its path before it breaks mid-word.
			lines[i] = strings.TrimRight(ansi.Wrap(line, width, "/"), "\n")
		}
	}
	return strings.Join(lines, "\n")
}

// renderProse renders src for the detail pane. A renderer error keeps the
// source, wrapped, so a bad span never blanks the step.
func renderProse(src string, width int, plain bool) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	out, err := renderMarkdown(src, width, plain)
	if err != nil || strings.TrimSpace(out) == "" {
		return fallbackProse(src, width)
	}
	return strings.TrimRight(out, "\n")
}

// fallbackProse is the source, wrapped, when the renderer fails or returns
// nothing. The raw syntax stays, and the line still fits the pane.
func fallbackProse(src string, width int) string {
	if width < 1 {
		width = 1
	}
	return strings.TrimRight(fitProse(ansi.Wordwrap(src, width, ""), width), "\n")
}

// prose is the step's Markdown rendered at width, cached so a running
// step's ticks don't render it again.
func (m *model) prose(stepID, src string, width int) string {
	if m.proseCache == nil {
		m.proseCache = map[proseKey]string{}
	}
	key := proseKey{step: stepID, width: width, src: src, plain: m.plain}
	if s, ok := m.proseCache[key]; ok {
		return s
	}
	m.proseRenders++
	s := renderProse(src, width, m.plain)
	m.proseCache[key] = s
	return s
}
