package tui

import (
	"fmt"
	"runtime/debug"
	"strings"
)

const homePage = "https://github.com/kjhaber/rollator"

// releaseVersion is set from main when a release build stamps it in.
// Empty or "dev" means fall back to the module or VCS version.
var releaseVersion string

// SetReleaseVersion records the version a release build was stamped with.
func SetReleaseVersion(v string) { releaseVersion = v }

// Version is rollator's version, for --version and the Help screen.
func Version() string { return version() }

// helpSections are the keys, grouped by what you're doing. The Help screen
// shows them; keep them in step with key().
var helpSections = []struct {
	title string
	keys  [][2]string
}{
	{"Running", [][2]string{
		{"enter", "run the step and stay on it (with a command picked: just that command)"},
		{"double-click", "run the clicked command"},
		{"n  shift+enter", "run, then move on: to the next step needing attention, or the next command"},
		{"r / R", "run the whole step: stay / move on"},
		{"a", "run on until something needs you"},
		{"e", "edit a copy of the step's commands and run it"},
		{"ctrl+c  esc", "interrupt what's running"},
		{"K", "kill -9 a command that ctrl+c didn't stop"},
	}},
	{"Moving", [][2]string{
		{"↑ ↓  k j", "select a step, or a command (above the first step: the introduction)"},
		{"→ l", "pick single commands in the step"},
		{"← h  esc", "back to the step list"},
		{"click", "select a step, or pick the clicked command"},
		{"pgup pgdn  g G", "scroll the step's detail (or the mouse wheel)"},
		{"tab  !", "go to the shell pane for the selected block's session"},
	}},
	{"Reviewing", [][2]string{
		{"p / f", "pass / fail, with optional notes"},
		{"s", "skip the step"},
		{"u", "accept the output as the step's expected snapshot"},
		{"c", "copy the picked command, or the step's commands"},
		{"o", "open the last URL or file the step printed (a page, a screenshot)"},
		{"v", "show or hide the demo's diagram, with what the step works on marked"},
		{"t", "show or hide timestamps"},
	}},
	{"Other", [][2]string{
		{"?", "this help; ? again, esc or q closes it"},
		{"a", "(here in Help) about rollator"},
		{"q", "quit (offers to run cleanup)"}, // a directory menu says this returns there; see helpLines
	}},
}

// helpLines is the Help screen's body. From a directory of demos, q returns
// to that menu after the same cleanup offer as quitting one demo.
func (m *model) helpLines() []string {
	var out []string
	for i, s := range helpSections {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, bold.Render(s.title))
		for _, k := range s.keys {
			desc := k[1]
			if m.leaveToMenu && k[0] == "q" {
				desc = "leave this demo (offers to run cleanup) and return to the menu"
			}
			out = append(out, fmt.Sprintf("  %-16s %s", k[0], desc))
		}
	}
	out = append(out, "", "A step's prose and its if-fails note are rendered as Markdown.")
	out = append(out, "", `From your shell: eval "$(rollator exec DEMO.md --step id)"`)
	return out
}

// renderHelp draws the Help screen, scrolled to top, in w×h.
func (m *model) renderHelp() string {
	head := padRight(bold.Render("Help"), 6) + dim.Render("  rollator "+version()+" · "+homePage)
	body := m.helpLines()
	rows := max(1, m.h-4) // header, blank, rule, footer
	top := min(max(0, m.helpTop), max(0, len(body)-rows))
	m.helpTop = top
	body = body[top:min(len(body), top+rows)]
	for len(body) < rows {
		body = append(body, "")
	}
	for i, l := range body {
		body[i] = trunc(l, m.w)
	}
	foot := "?/esc: close · a: about rollator"
	if len(m.helpLines()) > rows {
		foot += " · ↑/↓: scroll"
	}
	return trunc(head, m.w) + "\n\n" + strings.Join(body, "\n") + "\n" + strings.Repeat("─", m.w) + "\n" + dim.Render(trunc(foot, m.w))
}

// renderAbout draws the About screen: name, home page, and the walker.
func (m *model) renderAbout() string {
	lines := []string{
		bold.Render("About"),
		"",
		bold.Render("rollator") + "  " + dim.Render(version()),
		"Markdown demos, stepped through so a person can see the system do what the demo says",
		homePage,
		"",
		dim.Render("A rollator is a wheeled walker: a little help to keep going, and stay active."),
		"",
	}
	art := walker(m.frame, m.w)
	rows := max(1, m.h-2)
	if len(lines)+len(art) <= rows {
		// Put the walker on the floor: at the bottom of the screen.
		for len(lines)+len(art) < rows {
			lines = append(lines, "")
		}
		lines = append(lines, art...)
	}
	lines = lines[:min(len(lines), rows)]
	for len(lines) < rows {
		lines = append(lines, "")
	}
	for i, l := range lines {
		lines[i] = trunc(l, m.w)
	}
	return strings.Join(lines, "\n") + "\n" + strings.Repeat("─", m.w) + "\n" + dim.Render(trunc("?: help · esc: back", m.w))
}

// The walker: an old man in a flat cap, stooped, head pushed forward,
// reaching down to the handles of his rollator (post, front strut, seat,
// two wheels), heading right. His legs take turns and the wheels turn.
var (
	walkerArt = []string{
		`         ▄▄`,
		`        (◦›`,
		`      ╭─╯`,
		`     ╱│╲`,
		`    ╱ │ ╲▁▁▁╷`,
		`      │     │╲`,
		`            ├─┤`,
		`            W  W`,
	}
	walkerLegs = [][2]string{
		{`     ╱ ╲`, `    ╱   ╲`},
		{`      │╲`, `      │ ╲`},
		{`      ││`, `      ││`},
		{`     ╱│`, `    ╱ │`},
	}
	walkerWheel = []rune("◐◓◑◒") // clockwise, rolling right
	walkerWidth = 17
)

// walker is frame f of the About screen's animation, each line at most
// width wide: the old man and his rollator crossing the screen, a column
// a frame, legs stepping and wheels turning as he goes, with the floor
// under him.
func walker(f, width int) []string {
	if width <= 0 {
		return nil
	}
	legs := walkerLegs[f%len(walkerLegs)]
	wheel := string(walkerWheel[f%len(walkerWheel)])
	art := append([]string{}, walkerArt...)
	n := len(art)
	art[n-2] = overlay(art[n-2], legs[0])
	art[n-1] = overlay(strings.ReplaceAll(art[n-1], "W", wheel), legs[1])
	x := f%(width+walkerWidth) - walkerWidth // enters at the left, leaves at the right
	out := make([]string, 0, n+1)
	for _, l := range art {
		row := []rune(strings.Repeat(" ", width))
		for i, r := range []rune(l) {
			if c := x + i; c >= 0 && c < width && r != ' ' {
				row[c] = r
			}
		}
		out = append(out, strings.TrimRight(string(row), " "))
	}
	return append(out, strings.Repeat("▔", width))
}

// version is rollator's version: the tag stamped into a release build,
// the module version when installed with go install, otherwise the
// commit it was built from.
func version() string {
	if releaseVersion != "" && releaseVersion != "dev" {
		return releaseVersion
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	// A real release, not "(devel)" or the pseudo-version Go stamps on a
	// local build (v0.0.0-20261230063027-54a273f7ffb2).
	if v := bi.Main.Version; v != "" && v != "(devel)" && !strings.HasPrefix(v, "v0.0.0-") {
		return strings.TrimSuffix(v, "+dirty")
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "dev"
	}
	rev = rev[:min(7, len(rev))]
	if dirty {
		rev += "-dirty"
	}
	return "dev " + rev
}

// overlay draws b's non-space characters over a.
func overlay(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	for len(ra) < len(rb) {
		ra = append(ra, ' ')
	}
	for i, r := range rb {
		if r != ' ' {
			ra[i] = r
		}
	}
	return string(ra)
}
