package plan

import (
	"strings"
	"testing"
)

const sample = "---\n" +
	"rollator:\n" +
	"  timeout: 30s\n" +
	"  redact: [TOK]\n" +
	"---\n" +
	"# Testplan: demo\n" +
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
	if p.Title != "Testplan: demo" {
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
	if ui.ID != "2" || len(ui.Blocks) != 0 || ui.Automated() {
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

// Step IDs stay short: a block's name attribute wins; a numbered heading
// is its number; anything else is a slug of its first four words.
func TestShortStepIDs(t *testing.T) {
	src := "# T\n\n" +
		"## 8. The owner approves through the UI and the loop commits\n\n```sh\ntrue\n```\n\n" +
		"## 12) Twelve\n\n```sh\ntrue\n```\n\n" +
		"## 3. Named\n\n```sh {name=custom}\ntrue\n```\n\n" +
		"## Check the logs for errors after the restart\n\nBy eye.\n\n" +
		"## Setup\n\n```sh\ntrue\n```\n"
	p, err := Parse("t.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.ID)
	}
	want := []string{"8", "12", "custom", "check-the-logs-for", "setup"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("ids %v, want %v", got, want)
	}
	if s := p.Steps[0]; s.LongID != "8-the-owner-approves-through-the-ui-and-the-loop-commits" {
		t.Errorf("long id %q", s.LongID)
	}
}
