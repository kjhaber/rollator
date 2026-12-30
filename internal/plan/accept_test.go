package plan

import (
	"strings"
	"testing"
)

func TestAcceptExpect(t *testing.T) {
	src := "# x\n\n## 1. New\n\n```sh\necho a\n```\n\n```assert\nexit 0\n```\n\n## 2. Old\n\n```sh\necho b\n```\n\n```expect\nstale\nlines\n```\n\nAfter.\n"
	p, err := Parse("x.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	// A block without an expect block gets one right after its fence.
	got := string(AcceptExpect([]byte(src), p.Steps[0].Blocks[0], "a\n"))
	want := "# x\n\n## 1. New\n\n```sh\necho a\n```\n\n```expect\na\n```\n\n```assert\nexit 0\n```\n\n## 2. Old\n\n```sh\necho b\n```\n\n```expect\nstale\nlines\n```\n\nAfter.\n"
	if got != want {
		t.Fatalf("insert:\n%s\nwant:\n%s", got, want)
	}

	// An existing expect block is replaced in place.
	got = string(AcceptExpect([]byte(src), p.Steps[1].Blocks[0], "b\n"))
	want = "# x\n\n## 1. New\n\n```sh\necho a\n```\n\n```assert\nexit 0\n```\n\n## 2. Old\n\n```sh\necho b\n```\n\n```expect\nb\n```\n\nAfter.\n"
	if got != want {
		t.Fatalf("replace:\n%s\nwant:\n%s", got, want)
	}

	// Output containing a fence gets a longer fence.
	got = string(AcceptExpect([]byte(src), p.Steps[0].Blocks[0], "```\n"))
	if p2, err := Parse("x.md", []byte(got)); err != nil || p2.Steps[0].Blocks[0].Expect.Text != "```\n" {
		t.Fatalf("fenced output: %v\n%s", err, got)
	}
}

// Accepting output keeps the expect fence's attributes, {order=any} too.
func TestAcceptKeepsExpectAttributes(t *testing.T) {
	src := "# x\n\n## 1. One\n\n```sh\necho a\n```\n\n```expect {order=any}\nold\n```\n"
	p, err := Parse("x.md", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := string(AcceptExpect([]byte(src), p.Steps[0].Blocks[0], "b\na\n"))
	if want := "```expect {order=any}\nb\na\n```"; !strings.Contains(got, want) {
		t.Errorf("got:\n%s", got)
	}
}
