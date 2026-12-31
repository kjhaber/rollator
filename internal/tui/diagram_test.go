package tui

import (
	"strings"
	"testing"
)

const diagramPlan = "# Demo: pictures\n" +
	"\n" +
	"A client, a server and a store.\n" +
	"\n" +
	"```mermaid\n" +
	"graph LR\n" +
	"client[curl] --> server[HTTP server] --> store[(Store)]\n" +
	"```\n" +
	"\n" +
	"## 1. Write\n" +
	"\n" +
	"```sh {highlight=client}\n" +
	"echo put\n" +
	"```\n" +
	"\n" +
	"```sh {highlight=server,store}\n" +
	"echo stored\n" +
	"```\n" +
	"\n" +
	"## 2. Sequence\n" +
	"\n" +
	"```mermaid\n" +
	"sequenceDiagram\n" +
	"curl->>cache: GET /k\n" +
	"```\n" +
	"\n" +
	"```sh\n" +
	"echo hit\n" +
	"```\n" +
	"\n" +
	"## 3. Unmarked\n" +
	"\n" +
	"```sh\n" +
	"true\n" +
	"```\n"

// v shows the diagram above the step, and the caption names the nodes the
// step works on; the highlight follows the selection, and v hides it.
func TestDiagramToggleFollowsSelection(t *testing.T) {
	h := start(t, diagramPlan)
	h.wait("A client, a server and a store.")
	if s, _ := h.snapshot(); strings.Contains(s, "graph LR") {
		t.Fatalf("mermaid source shown as prose:\n%s", s)
	}
	h.key("v")
	h.wait("HTTP server") // the introduction shows the demo's diagram, unmarked
	h.key("down")
	h.wait("here: client, server, store")
	h.key("right")
	h.waitFor("a picked command: its block's nodes", func(s string) bool {
		return strings.Contains(s, "here: client") && !strings.Contains(s, "here: client,")
	})
	h.key("down")
	h.wait("here: server, store")
	h.key("left", "down")
	h.waitFor("the step's own sequence diagram", func(s string) bool {
		return strings.Contains(s, "GET /k") && !strings.Contains(s, "HTTP server")
	})
	h.key("down")
	h.waitFor("the demo's diagram, no caption", func(s string) bool {
		return strings.Contains(s, "HTTP server") && !strings.Contains(s, "here:")
	})
	h.key("v")
	h.waitFor("the diagram hidden", func(s string) bool {
		return !strings.Contains(s, "HTTP server") && strings.Contains(s, "diagram hidden")
	})
}

func TestDiagramKeyWithoutDiagram(t *testing.T) {
	h := start(t, "# T\n\n## S\n\n```sh\ntrue\n```\n")
	h.wait("S")
	h.key("v")
	h.wait("no diagram: add a ```mermaid fence")
}

// A diagram that doesn't draw says why, with its line, instead of a picture.
func TestDiagramRenderError(t *testing.T) {
	h := start(t, "# T\n\n```mermaid\npie title Pets\n```\n\n## S\n\n```sh\ntrue\n```\n")
	h.wait("S")
	h.key("v")
	h.wait("diagram at line 3 didn't draw:")
	h.wait("unsupported")
}

func TestHelpListsDiagram(t *testing.T) {
	h := start(t, diagramPlan)
	h.key("?")
	h.wait("show or hide the demo's diagram")
}

// With the diagram drawn above it, a click on a command still picks that
// command, and the caption follows the pick.
func TestClickPicksCommandUnderDiagram(t *testing.T) {
	h := start(t, diagramPlan)
	h.wait("A client, a server and a store.")
	h.key("v", "down")
	h.wait("here: client, server, store")
	h.click("echo stored", true)
	h.wait("▸ echo stored")
	h.wait("here: server, store")
}
