package diagram

import (
	"regexp"
	"strings"
	"testing"
)

const flow = "graph LR\nclient[curl] -->|PUT| server[HTTP server]\nserver --> store\n"

// mark shows which cells a highlight covers, in plain text.
func mark(s string) string { return "«" + s + "»" }

func TestRenderFlowchart(t *testing.T) {
	out, err := Render(flow, nil, 100, mark)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"curl", "HTTP server", "store", "PUT", "┌"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "«") {
		t.Errorf("marked without a highlight:\n%s", out)
	}
	if strings.Contains(out, "<span") || strings.HasSuffix(out, " \n") {
		t.Errorf("markup or trailing space left:\n%q", out)
	}
}

// A highlighted node's label and box are marked, and nothing else.
func TestRenderHighlightsNodeAndBox(t *testing.T) {
	out, err := Render(flow, []string{"server"}, 100, mark)
	if err != nil {
		t.Fatal(err)
	}
	got := marked(out)
	if !strings.Contains(got, "HTTP server") {
		t.Errorf("label not marked: %q in\n%s", got, out)
	}
	if strings.Contains(got, "curl") || strings.Contains(got, "store") {
		t.Errorf("other nodes marked: %q in\n%s", got, out)
	}
	// The box: its corners and sides, top to bottom.
	for _, c := range "┌┐└┘" {
		if strings.Count(got, string(c)) != 1 {
			t.Errorf("corner %c marked %d times: %q in\n%s", c, strings.Count(got, string(c)), got, out)
		}
	}
	// The edge into the box is not part of it.
	if strings.Contains(got, "PUT") || strings.Contains(got, "─►") {
		t.Errorf("edge marked: %q in\n%s", got, out)
	}
}

// Boxes are drawn tight, without blank rows inside: a pane is short. The
// label sits on the row under the top border.
func TestRenderCompactBoxes(t *testing.T) {
	out, err := Render(flow, nil, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "HTTP server") {
		t.Errorf("want 3 rows, the labels in the middle:\n%s", out)
	}
}

// marked is every marked cell, in reading order.
func marked(out string) string {
	var b strings.Builder
	for _, m := range regexp.MustCompile(`«([^»]*)»`).FindAllStringSubmatch(out, -1) {
		b.WriteString(m[1])
	}
	return b.String()
}

// Several nodes, and names the source writes with a shape or a class.
func TestRenderHighlightsSeveral(t *testing.T) {
	out, err := Render("graph TD\na[(Store)]:::x --> b{{Check}}\nclassDef x color:#00ff00\n", []string{"a", "b"}, 100, mark)
	if err != nil {
		t.Fatal(err)
	}
	if got := marked(out); !strings.Contains(got, "Store") || !strings.Contains(got, "Check") {
		t.Errorf("not both marked:\n%s", out)
	}
}

// Sequence diagrams draw; their participants take no highlight.
func TestRenderSequence(t *testing.T) {
	out, err := Render("sequenceDiagram\nparticipant C as curl\nC->>S: PUT /k\nS-->>C: 201\n", []string{"C"}, 100, mark)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "PUT /k") || strings.Contains(out, "«") {
		t.Errorf("sequence:\n%s", out)
	}
}

func TestRenderErrors(t *testing.T) {
	for _, src := range []string{"", "pie title Pets\n\"Dogs\" : 3\n", "graph LR\nclassDef\n"} {
		if out, err := Render(src, nil, 80, mark); err == nil {
			t.Errorf("%q: no error; drew\n%s", src, out)
		}
	}
}

// A highlight never changes the layout: the markup that finds the marked
// cells doesn't count toward the width, so a drawing that fits plain fits
// marked, and draws the same.
func TestHighlightKeepsLayout(t *testing.T) {
	src := "graph TD\nshell[demo shell] -->|kv| kv[kv.sh]\nshell -->|curl| http[HTTP server]\nkv --> store[(store dir)]\nhttp --> store\nhttp --> log[http.log]\n"
	plain, err := Render(src, nil, 105, nil)
	if err != nil {
		t.Fatal(err)
	}
	here, err := Render(src, []string{"http", "store"}, 105, mark)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.NewReplacer("«", "", "»", "").Replace(here); got != plain {
		t.Errorf("layout changed by the highlight:\n%s\nwant\n%s", got, plain)
	}
	if !strings.Contains(plain, "HTTP server") {
		t.Errorf("label overdrawn:\n%s", plain)
	}
}

// A narrow pane asks for a narrower drawing; a nil mark draws plain text.
func TestRenderFitsWidth(t *testing.T) {
	wide, err := Render(flow, nil, 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	narrow, err := Render(flow, nil, 30, nil)
	if err != nil {
		t.Fatal(err)
	}
	if width(narrow) >= width(wide) {
		t.Errorf("narrow %d not narrower than %d:\n%s", width(narrow), width(wide), narrow)
	}
}

func width(s string) int {
	w := 0
	for _, l := range strings.Split(s, "\n") {
		w = max(w, len([]rune(l)))
	}
	return w
}
