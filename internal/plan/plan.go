// Package plan parses rollator demos: Markdown files whose ## headings
// are steps, whose sh/bash fences are commands, and whose expect/assert
// fences check the command before them.
package plan

import (
	"slices"
	"time"
)

// Kind says where a step sits in a run.
type Kind int

const (
	KindNormal  Kind = iota
	KindSetup        // runs first; a failure stops the demo
	KindCleanup      // always runs, even after a failure or quit
)

// Meta is the demo's frontmatter, under the "rollator" key.
type Meta struct {
	Timeout string   `yaml:"timeout"` // per command block, e.g. "60s"
	Redact  []string `yaml:"redact"`  // shell variables whose values are masked in output and reports
	Browser bool     `yaml:"browser"` // run the browser bridge, for `rollator browser` actions
	Pages   []string `yaml:"pages"`   // page files naming the browser's apps, pages and elements; needs Browser
}

// Plan is a parsed demo.
type Plan struct {
	Path     string
	Title    string
	Intro    string // Markdown between the title and the first step
	Meta     Meta
	Steps    []*Step
	Diagrams []Diagram // mermaid fences in the introduction: the demo's picture
}

// Step is one ## section of the demo.
type Step struct {
	ID                string // the shortest whole-word prefix of Name no other step's name starts with ("-2" on a repeat)
	Name              string // first block's name attribute, else a slug of the heading without its number
	Title             string
	Kind              Kind
	Description       string // the section's Markdown, minus its command/expect/assert fences
	Blocks            []*Block
	Diagrams          []Diagram // its own mermaid fences, shown in place of the demo's
	ExcludeFromRunAll bool      // Runme's attribute: skipped by `run` unless asked for
	Line              int       // 1-based line of the heading
}

// Automated reports whether the step has something to run. A step without
// commands is a manual step: a person follows its description and gives
// the verdict.
func (s *Step) Automated() bool { return len(s.Blocks) > 0 }

// Block is one command fence and the checks that follow it.
type Block struct {
	Lang    string
	Attrs   map[string]string
	Code    string
	Line    int // 1-based line of the opening fence
	EndLine int // 1-based line of the closing fence
	Expect  *Expect
	Asserts []string // one assertion per line, unparsed

	Timeout    time.Duration // {timeout=…}; zero means the demo's
	Signal     string        // {signal=…}: what stops it, INT (Ctrl-C) when empty; TERM, KILL, HUP or QUIT
	Interrupt  time.Duration // {interrupt=…}: send Signal after this long, as a person would
	Session    string        // {session=…}: which persistent shell runs it; empty is the default
	Background bool          // {background=true}: start it and don't wait; the session stays busy
	IfFails    []Guidance    // what to do when it fails: if-fails fences after it
	Highlight  []string      // {highlight=a,b}: the diagram's nodes this block works on
}

// Expect is an expected-output snapshot.
type Expect struct {
	Text    string
	Attrs   map[string]string
	Line    int
	EndLine int
}

// Command is one top-level shell command in a block, by whole lines.
type Command struct {
	Text      string
	StartLine int // 1-based, within the block's code
	EndLine   int
}

// Guidance is an if-fails fence: Markdown telling the person what to do
// when the command before it fails. When is "" for any failure, or
// "timeout" for a timeout only.
type Guidance struct {
	When string
	Text string
	Line int
}

// Guidance is what to show when the block failed: on a timeout, its
// timeout guidance if it has one; otherwise its general guidance.
func (b *Block) Guidance(timedOut bool) string {
	general := ""
	for _, g := range b.IfFails {
		switch {
		case g.When == "timeout" && timedOut:
			return g.Text
		case g.When == "" && general == "":
			general = g.Text
		}
	}
	return general
}

// Diagram is a mermaid fence: a picture of the system, for the stepper's v.
type Diagram struct {
	Source string
	Line   int // 1-based line of the opening fence
}

// ShownDiagrams is what the stepper draws for the step: its own diagrams,
// else the demo's.
func (s *Step) ShownDiagrams(p *Plan) []Diagram {
	if len(s.Diagrams) > 0 {
		return s.Diagrams
	}
	return p.Diagrams
}

// Highlight is the nodes the step's blocks name, in order, each once.
func (s *Step) Highlight() []string {
	var out []string
	for _, b := range s.Blocks {
		for _, n := range b.Highlight {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}
