package plan

import (
	"strings"
	"testing"
)

const diagramDemo = "# Demo\n" +
	"\n" +
	"What it is.\n" +
	"\n" +
	"```mermaid\n" +
	"graph LR\n" +
	"client --> server --> store\n" +
	"```\n" +
	"\n" +
	"## 1. Write\n" +
	"\n" +
	"Writes a key.\n" +
	"\n" +
	"```sh {highlight=client,server}\n" +
	"echo put\n" +
	"```\n" +
	"\n" +
	"```sh {highlight=\" store \"}\n" +
	"echo stored\n" +
	"```\n" +
	"\n" +
	"## 2. Its own picture\n" +
	"\n" +
	"```mermaid\n" +
	"sequenceDiagram\n" +
	"participant cache\n" +
	"```\n" +
	"\n" +
	"```sh {highlight=cache}\n" +
	"echo hit\n" +
	"```\n" +
	"\n" +
	"## 3. Plain\n" +
	"\n" +
	"```sh\n" +
	"true\n" +
	"```\n"

// Mermaid fences under the title are the demo's diagram; one in a step is
// that step's own. Both leave the prose, as command fences do: the stepper
// draws them with v instead of showing their source.
func TestDiagramsAndHighlights(t *testing.T) {
	p, err := Parse("d.md", []byte(diagramDemo))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Diagrams) != 1 || p.Diagrams[0].Line != 5 || p.Diagrams[0].Source != "graph LR\nclient --> server --> store\n" {
		t.Fatalf("demo diagrams %+v", p.Diagrams)
	}
	if strings.Contains(p.Intro, "graph") || p.Intro != "What it is." {
		t.Errorf("intro %q", p.Intro)
	}
	write, own, plain := p.Steps[0], p.Steps[1], p.Steps[2]
	if len(write.Diagrams) != 0 {
		t.Errorf("write has its own diagrams: %+v", write.Diagrams)
	}
	if got := strings.Join(write.Blocks[0].Highlight, " "); got != "client server" {
		t.Errorf("block 1 highlight %q", got)
	}
	if got := strings.Join(write.Blocks[1].Highlight, " "); got != "store" {
		t.Errorf("block 2 highlight %q", got)
	}
	if len(own.Diagrams) != 1 || !strings.HasPrefix(own.Diagrams[0].Source, "sequenceDiagram") {
		t.Errorf("own diagrams %+v", own.Diagrams)
	}
	if strings.Contains(own.Description, "sequenceDiagram") {
		t.Errorf("description keeps the diagram: %q", own.Description)
	}
	if plain.Blocks[0].Highlight != nil {
		t.Errorf("plain highlight %v", plain.Blocks[0].Highlight)
	}

	// The diagram a step shows: its own, else the demo's.
	if d := write.ShownDiagrams(p); len(d) != 1 || d[0].Line != 5 {
		t.Errorf("write shows %+v", d)
	}
	if d := own.ShownDiagrams(p); len(d) != 1 || d[0].Line != 24 {
		t.Errorf("own shows %+v", d)
	}
	// What a step highlights: every block's nodes, in order, once each.
	if got := strings.Join(write.Highlight(), " "); got != "client server store" {
		t.Errorf("step highlight %q", got)
	}
}

// A mermaid fence without a diagram (only an intro) still counts as the
// demo's; and a demo with no title keeps its diagrams too.
func TestDiagramOnlyIntroduction(t *testing.T) {
	p, err := Parse("d.md", []byte("# T\n\n```mermaid\ngraph TD\na --> b\n```\n\n## S\n\n```sh {highlight=b}\ntrue\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Intro != "" || len(p.Diagrams) != 1 {
		t.Errorf("intro %q, diagrams %+v", p.Intro, p.Diagrams)
	}
}

// A highlight names nodes the step's diagram has: a typo, or a demo with no
// diagram, is caught before anything runs, with the file and line.
func TestHighlightErrors(t *testing.T) {
	demo := "# T\n\n```mermaid\ngraph LR\nclient --> server\n```\n\n## S\n\n"
	for _, bad := range []struct{ src, says string }{
		{"```sh {highlight=sever}\ntrue\n```", `d.md:10: highlight=sever: the diagram at line 3 has no node "sever"`},
		{"```sh {highlight=client,,server}\ntrue\n```", `d.md:10: highlight="client,,server": want node names separated by commas`},
		{"```sh {highlight=\"cli ent\"}\ntrue\n```", `want node names separated by commas`},
		{"```sh {highlight=serv}\ntrue\n```", `has no node "serv"`}, // whole words only
	} {
		_, err := Parse("d.md", []byte(demo+bad.src+"\n"))
		if err == nil || !strings.Contains(err.Error(), bad.says) {
			t.Errorf("%s: got %v, want %q", bad.src, err, bad.says)
		}
	}
	_, err := Parse("d.md", []byte("# T\n\n## S\n\n```sh {highlight=server}\ntrue\n```\n"))
	if err == nil || !strings.Contains(err.Error(), "d.md:5: highlight=server: the demo has no mermaid diagram") {
		t.Errorf("no diagram: got %v", err)
	}
	// A step's own diagram is the one its highlights name.
	_, err = Parse("d.md", []byte(demo+"```mermaid\ngraph LR\ncache\n```\n\n```sh {highlight=client}\ntrue\n```\n"))
	if err == nil || !strings.Contains(err.Error(), `the diagram at line 10 has no node "client"`) {
		t.Errorf("own diagram: got %v", err)
	}
}
