package plan

import (
	"strings"
	"testing"
	"time"
)

const sample = "---\n" +
	"rollator:\n" +
	"  timeout: 30s\n" +
	"  redact: [TOK]\n" +
	"---\n" +
	"# Demo: sample\n" +
	"\n" +
	"Intro text.\n" +
	"\n" +
	"## Setup\n" +
	"\n" +
	"```sh\n" +
	"export T=$(mktemp -d)\n" +
	"```\n" +
	"\n" +
	"## 1. Say hello\n" +
	"\n" +
	"Prints a greeting.\n" +
	"\n" +
	"```sh {name=hello}\n" +
	"echo hello\n" +
	"```\n" +
	"\n" +
	"**Expect:** `hello`.\n" +
	"\n" +
	"```expect\n" +
	"hello\n" +
	"```\n" +
	"\n" +
	"```assert\n" +
	"exit 0\n" +
	"stdout contains \"hell\"\n" +
	"```\n" +
	"\n" +
	"```json\n" +
	"{\"just\": \"an example\"}\n" +
	"```\n" +
	"\n" +
	"## 2. Look at the UI\n" +
	"\n" +
	"Open the page and check the banner.\n" +
	"\n" +
	"## 3. Slow one\n" +
	"\n" +
	"```bash { \"name\": \"slow\", \"excludeFromRunAll\": \"true\" }\n" +
	"sleep 100\n" +
	"```\n" +
	"\n" +
	"## Cleanup\n" +
	"\n" +
	"```sh\n" +
	"rm -rf \"$T\"\n" +
	"```\n"

func TestParse(t *testing.T) {
	p, err := Parse("demo.md", []byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Demo: sample" {
		t.Errorf("title = %q", p.Title)
	}
	if !strings.Contains(p.Intro, "Intro text.") {
		t.Errorf("intro = %q", p.Intro)
	}
	if p.Meta.Timeout != "30s" || len(p.Meta.Redact) != 1 || p.Meta.Redact[0] != "TOK" {
		t.Errorf("meta = %+v", p.Meta)
	}
	if len(p.Steps) != 5 {
		t.Fatalf("got %d steps", len(p.Steps))
	}

	setup := p.Steps[0]
	if setup.Kind != KindSetup || setup.ID != "setup" || len(setup.Blocks) != 1 {
		t.Errorf("setup = %+v", setup)
	}

	hello := p.Steps[1]
	if hello.ID != "hello" || hello.Title != "1. Say hello" || hello.Kind != KindNormal {
		t.Errorf("hello = %+v", hello)
	}
	if len(hello.Blocks) != 1 {
		t.Fatalf("hello blocks = %d", len(hello.Blocks))
	}
	b := hello.Blocks[0]
	if b.Code != "echo hello\n" || b.Expect == nil || b.Expect.Text != "hello\n" {
		t.Errorf("block = %+v expect=%+v", b, b.Expect)
	}
	if len(b.Asserts) != 2 || b.Asserts[1] != `stdout contains "hell"` {
		t.Errorf("asserts = %q", b.Asserts)
	}
	if !strings.Contains(hello.Description, "Prints a greeting.") ||
		!strings.Contains(hello.Description, "**Expect:**") ||
		!strings.Contains(hello.Description, `{"just": "an example"}`) {
		t.Errorf("description = %q", hello.Description)
	}
	if strings.Contains(hello.Description, "echo hello") {
		t.Errorf("description includes the command: %q", hello.Description)
	}
	if !hello.Automated() {
		t.Error("hello should be automated")
	}

	ui := p.Steps[2]
	if ui.ID != "look" || len(ui.Blocks) != 0 || ui.Automated() {
		t.Errorf("ui = %+v", ui)
	}

	slow := p.Steps[3]
	if slow.ID != "slow" || !slow.ExcludeFromRunAll || slow.Blocks[0].Lang != "bash" {
		t.Errorf("slow = %+v", slow)
	}

	if p.Steps[4].Kind != KindCleanup {
		t.Errorf("cleanup kind = %v", p.Steps[4].Kind)
	}
}

func TestParseRejectsOrphanExpect(t *testing.T) {
	src := "# x\n\n## 1\n\n```expect\nhi\n```\n"
	if _, err := Parse("x.md", []byte(src)); err == nil || !strings.Contains(err.Error(), "x.md:5") {
		t.Fatalf("want error at x.md:5, got %v", err)
	}
}

func TestParseIgnoresHeadingsInsideFences(t *testing.T) {
	src := "# x\n\n## 1. One\n\n```sh\n# not a heading\necho a\n```\n"
	p, err := Parse("x.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 1 || p.Steps[0].Blocks[0].Code != "# not a heading\necho a\n" {
		t.Fatalf("steps = %+v", p.Steps)
	}
}

func TestParseAttrs(t *testing.T) {
	cases := map[string]map[string]string{
		"{name=a excludeFromRunAll=true}":  {"name": "a", "excludeFromRunAll": "true"},
		`{ name="a b" }`:                   {"name": "a b"},
		`{"name":"a","interactive":false}`: {"name": "a", "interactive": "false"},
		"":                                 {},
	}
	for in, want := range cases {
		got, err := parseAttrs(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if len(got) != len(want) {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%q: %s=%q want %q", in, k, got[k], v)
			}
		}
	}
}

// A step's name is a slug of its heading without the heading's number (or
// its first block's name attribute). Its id is the shortest prefix of the
// name, in whole words, that no other step's name starts with; a repeated
// name gets "-2". Numbers never count, so inserting a step renames nothing.
func TestStepIDs(t *testing.T) {
	src := "# T\n\n" +
		"## 8. The owner approves through the UI and the loop commits\n\n```sh\ntrue\n```\n\n" +
		"## 12) The owner rejects it\n\n```sh\ntrue\n```\n\n" +
		"## 3. Named\n\n```sh {name=custom}\ntrue\n```\n\n" +
		"## Check the logs for errors after the restart\n\nBy eye.\n\n" +
		"## Check the config\n\nBy eye.\n\n" +
		"## Compact\n\nBy eye.\n\n" +
		"## Check the logs for errors after the restart\n\nAgain.\n\n" +
		"## Setup\n\n```sh\ntrue\n```\n"
	p, err := Parse("t.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.ID)
	}
	want := []string{"the-owner-approves", "the-owner-rejects", "custom", "check-the-logs", "check-the-config", "compact", "check-the-logs-2", "setup"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("ids\n %v\nwant\n %v", got, want)
	}
	if n := p.Steps[0].Name; n != "the-owner-approves-through-the-ui-and-the-loop-commits" {
		t.Errorf("name %q", n)
	}

	// References: an id, then a whole name, then any prefix of a name; the
	// first step that matches wins.
	for ref, want := range map[string]string{
		"the-owner-approves": "the-owner-approves",
		"the-owner-a":        "the-owner-approves",
		"the":                "the-owner-approves",
		"the-owner-r":        "the-owner-rejects",
		"check-the-logs-for-errors-after-the-restart": "check-the-logs",
		"check-the-logs-2":                            "check-the-logs-2",
		"check":                                       "check-the-logs",
		"comp":                                        "compact",
		"custom":                                      "custom",
	} {
		if s := p.Find(ref); s == nil || s.ID != want {
			t.Errorf("Find(%q) = %v, want %s", ref, s, want)
		}
	}
	for _, ref := range []string{"nope", "8", ""} {
		if s := p.Find(ref); s != nil {
			t.Errorf("Find(%q) = %s, want none", ref, s.ID)
		}
	}
}

// A fence can name the terminal session that runs it, and can leave a
// command running there. A bad name, or checks on a command that hasn't
// finished, is a parse error.
func TestSessionAttribute(t *testing.T) {
	src := "# T\n\n## Serve\n\n```sh {session=server}\necho ready\n```\n\n```sh {session=default}\necho here\n```\n\n```sh {session=server background=true}\ntail -f log\n```\n"
	p, err := Parse("t.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	b := p.Steps[0].Blocks
	if b[0].Session != "server" || b[0].Background {
		t.Errorf("block 0: session %q background %v", b[0].Session, b[0].Background)
	}
	if b[1].Session != "" || b[1].Background {
		t.Errorf("default: session %q background %v", b[1].Session, b[1].Background)
	}
	if b[2].Session != "server" || !b[2].Background {
		t.Errorf("background: session %q background %v", b[2].Session, b[2].Background)
	}

	for _, bad := range []struct{ src, says string }{
		{"```sh {session=}\nx\n```", "session"},
		{"```sh {session=a/b}\nx\n```", "session"},
		{"```sh {session=1server}\nx\n```", "session"},
		{"```sh {session=server background=yes}\nx\n```", "background"},
		{"```sh {session=server background=true timeout=1s}\nx\n```", "background"},
		{"```sh {background=true interrupt=1s}\nx\n```", "background"},
		{"```sh {background=true signal=TERM}\nx\n```", "background"},
		{"```sh {background=true}\ntail -f log\n```\n\n```expect\nhi\n```", "background"},
		{"```sh {background=true}\ntail -f log\n```\n\n```assert\nexit 0\n```", "background"},
	} {
		_, err := Parse("t.md", []byte("# T\n\n## S\n\n"+bad.src+"\n"))
		if err == nil || !strings.Contains(err.Error(), bad.says) {
			t.Errorf("%s: err = %v, want it to mention %s", bad.src, err, bad.says)
		}
	}
}

// Blocks may set their own timeout, the signal that stops them, and an
// interrupt: a Ctrl-C the plan sends itself after a while.
func TestBlockStopAttributes(t *testing.T) {
	src := "# T\n\n## Serve\n\n```sh {timeout=2m signal=kill}\nserve\n```\n\n```sh {interrupt=3s}\ntail -f log\n```\n"
	p, err := Parse("t.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	b0, b1 := p.Steps[0].Blocks[0], p.Steps[0].Blocks[1]
	if b0.Timeout != 2*time.Minute || b0.Signal != "KILL" || b0.Interrupt != 0 {
		t.Errorf("block 0: %v %q %v", b0.Timeout, b0.Signal, b0.Interrupt)
	}
	if b1.Timeout != 0 || b1.Signal != "" || b1.Interrupt != 3*time.Second {
		t.Errorf("block 1: %v %q %v", b1.Timeout, b1.Signal, b1.Interrupt)
	}

	for _, bad := range []struct{ src, says string }{
		{"```sh {timeout=soon}\nx\n```", "t.md:5: timeout"},
		{"```sh {timeout=0s}\nx\n```", "t.md:5: timeout"},
		{"```sh {interrupt=-1s}\nx\n```", "t.md:5: interrupt"},
		{"```sh {signal=STOP}\nx\n```", "t.md:5: signal"},
	} {
		_, err := Parse("t.md", []byte("# T\n\n## S\n\n"+bad.src+"\n"))
		if err == nil || !strings.Contains(err.Error(), bad.says) {
			t.Errorf("%s: err = %v", bad.src, err)
		}
	}
	// The plan's own timeout must be a real, finite duration too.
	for _, tm := range []string{"forever", "0", "-5s"} {
		_, err := Parse("t.md", []byte("---\nrollator:\n  timeout: "+tm+"\n---\n# T\n"))
		if err == nil || !strings.Contains(err.Error(), "timeout") {
			t.Errorf("frontmatter timeout %s: err = %v", tm, err)
		}
	}
}

// if-fails fences tell the person what to do when the command before
// them fails; "if-fails timeout" only when it times out. They aren't
// part of the step's description.
func TestIfFails(t *testing.T) {
	src := "# T\n\n## Serve\n\nStart it.\n\n```sh\nserve\n```\n\n```if-fails\nCheck **port 8080** is free.\n```\n\n```if-fails timeout\nIt may be waiting on the database.\n```\n"
	p, err := Parse("t.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	st := p.Steps[0]
	g := st.Blocks[0].IfFails
	if len(g) != 2 || g[0].When != "" || g[0].Text != "Check **port 8080** is free." || g[1].When != "timeout" || g[1].Text != "It may be waiting on the database." {
		t.Fatalf("if-fails: %+v", g)
	}
	if st.Description != "Start it." {
		t.Errorf("description %q", st.Description)
	}
	for _, bad := range []struct{ src, says string }{
		{"## S\n\n```if-fails\nx\n```\n", "t.md:5: if-fails block has no command block before it"},
		{"## S\n\n```sh\nx\n```\n\n```if-fails soon\ny\n```\n", "t.md:9: if-fails"},
	} {
		_, err := Parse("t.md", []byte("# T\n\n"+bad.src))
		if err == nil || !strings.Contains(err.Error(), bad.says) {
			t.Errorf("%q: err = %v", bad.src, err)
		}
	}
}

// Guidance picks what to show for a failed block: the timeout's own on a
// timeout, else the general one.
func TestGuidance(t *testing.T) {
	b := &Block{IfFails: []Guidance{{Text: "general"}, {When: "timeout", Text: "slow"}}}
	if g := b.Guidance(false); g != "general" {
		t.Errorf("failure: %q", g)
	}
	if g := b.Guidance(true); g != "slow" {
		t.Errorf("timeout: %q", g)
	}
	only := &Block{IfFails: []Guidance{{Text: "general"}}}
	if g := only.Guidance(true); g != "general" {
		t.Errorf("timeout without its own: %q", g)
	}
	if g := (&Block{IfFails: []Guidance{{When: "timeout", Text: "slow"}}}).Guidance(false); g != "" {
		t.Errorf("failure with only timeout guidance: %q", g)
	}
}

// browser: true in the frontmatter asks for the browser bridge.
func TestFrontmatterBrowser(t *testing.T) {
	p, err := Parse("t.md", []byte("---\nrollator:\n  browser: true\n---\n# T\n"))
	if err != nil || !p.Meta.Browser {
		t.Fatalf("browser: true: Meta = %+v, err = %v", p.Meta, err)
	}
	p, err = Parse("t.md", []byte("# T\n"))
	if err != nil || p.Meta.Browser {
		t.Fatalf("no frontmatter: Meta = %+v, err = %v", p.Meta, err)
	}
	if _, err := Parse("t.md", []byte("---\nrollator:\n  browser: sometimes\n---\n# T\n")); err == nil {
		t.Error("browser: sometimes parsed")
	}
}

// pages: names page files for the browser's element names; it means
// nothing without the bridge, so it needs browser: true.
func TestFrontmatterPages(t *testing.T) {
	p, err := Parse("t.md", []byte("---\nrollator:\n  browser: true\n  pages: [greeter.pages.json, shop.pages.yaml]\n---\n# T\n"))
	if err != nil || len(p.Meta.Pages) != 2 || p.Meta.Pages[0] != "greeter.pages.json" {
		t.Fatalf("pages: Meta = %+v, err = %v", p.Meta, err)
	}
	_, err = Parse("t.md", []byte("---\nrollator:\n  pages: [greeter.pages.json]\n---\n# T\n"))
	if err == nil || !strings.Contains(err.Error(), "browser: true") {
		t.Errorf("pages without browser: err = %v", err)
	}
}
