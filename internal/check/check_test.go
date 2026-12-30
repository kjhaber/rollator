package check

import (
	"strings"
	"testing"
)

func TestSnapshot(t *testing.T) {
	cases := []struct {
		name, want, got string
		ok              bool
	}{
		{"exact", "a\nb\n", "a\nb\n", true},
		{"trailing space and blank lines ignored", "a\nb\n", "a  \nb\n\n", true},
		{"mismatch", "a\nb\n", "a\nc\n", false},
		{"inline wildcard", "id: [..]\n", "id: 42\n", true},
		{"inline wildcard in middle", `{"expires":"[..]"} heartbeat 200`, `{"expires":"2026-12-27T10:00:00Z"} heartbeat 200`, true},
		{"inline wildcard must match rest", "id: [..] ok\n", "id: 42 bad\n", false},
		{"line wildcard", "start\n...\nend\n", "start\nx\ny\nend\n", true},
		{"line wildcard matches zero lines", "start\n...\nend\n", "start\nend\n", true},
		{"leading line wildcard", "...\nend\n", "x\ny\nend\n", true},
		{"trailing line wildcard", "start\n...\n", "start\nx\n", true},
		{"missing line", "a\nb\nc\n", "a\nb\n", false},
		{"extra line", "a\n", "a\nb\n", false},
		{"regex chars are literal", "a.c\n", "abc\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diff, ok := Snapshot(c.want, c.got)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v; diff:\n%s", ok, c.ok, diff)
			}
			if !ok && diff == "" {
				t.Fatal("failed match has no diff")
			}
		})
	}
}

func TestAssert(t *testing.T) {
	out := Output{
		Stdout: "no token: 401\n{\"busy\":true,\"item\":\"job-1\"}\n[\"worker-1\"]\n",
		Stderr: "warning: slow\n",
		Exit:   0,
	}
	cases := []struct {
		expr string
		ok   bool
	}{
		{"exit 0", true},
		{"exit 1", false},
		{"exit != 0", false},
		{`stdout contains "no token: 401"`, true},
		{`stdout contains "nope"`, false},
		{`stdout not contains "nope"`, true},
		{`stderr contains 'slow'`, true},
		{`stdout matches /^no token: \d+$/`, true},
		{`stdout matches /^busy/`, false},
		{`line 2 jq '.busy == true'`, true},
		{`line 2 jq '.item | startswith("job-")'`, true},
		{`line 2 jq '.busy == false'`, false},
		{`line -1 jq '. == ["worker-1"]'`, true},
		{`line 1 == "no token: 401"`, true},
		{`line 1 == "no token: 402"`, false},
		{`stdout jq '.'`, false}, // three lines, only two are JSON
		{`line 9 contains "x"`, false},
	}
	for _, c := range cases {
		t.Run(c.expr, func(t *testing.T) {
			a, err := ParseAssertion(c.expr)
			if err != nil {
				t.Fatal(err)
			}
			r := a.Check(out)
			if r.Pass != c.ok {
				t.Fatalf("pass = %v, want %v (%s)", r.Pass, c.ok, r.Message)
			}
			if !r.Pass && r.Message == "" {
				t.Fatal("failure has no message")
			}
		})
	}
}

func TestParseAssertionErrors(t *testing.T) {
	for _, bad := range []string{
		"",
		"exit",
		"exit abc",
		"stdout",
		"stdout wobbles 'x'",
		`stdout contains "unterminated`,
		"stdout matches /(/",
		"stdout jq '.['",
		"line x contains 'a'",
	} {
		if _, err := ParseAssertion(bad); err == nil {
			t.Errorf("%q: want error", bad)
		} else if !strings.Contains(err.Error(), "") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// With order=any, lines match as a multiset: each expected line (with
// [..] wildcards) takes a different output line, in any order. Extra
// output lines fail it, unless the expect block has a "..." line.
func TestSnapshotAnyOrder(t *testing.T) {
	for _, c := range []struct {
		name, want, got string
		ok              bool
		says            []string // in the failure message
	}{
		{"same order", "a\nb\nc\n", "a\nb\nc\n", true, nil},
		{"shuffled", "a\nb\nc\n", "c\na\nb\n", true, nil},
		{"duplicates count", "job done\njob done\n", "job done\n", false, []string{"missing:", "job done"}},
		{"wildcards", "worker-[..] started\nworker-[..] started\nall up\n", "worker-2 started\nall up\nworker-1 started\n", true, nil},
		// Needs real matching: a greedy pass gives "x[..]" the line "xy" and
		// then "xy" has nothing left.
		{"no greedy trap", "x[..]\nxy\n", "xy\nxz\n", true, nil},
		{"unexpected line", "a\nb\n", "b\nboom\na\n", false, []string{"unexpected:", "boom"}},
		{"extra allowed with ...", "a\n...\nb\n", "b\nnoise\na\nmore\n", true, nil},
		{"missing with ...", "a\n...\n", "b\n", false, []string{"missing:", "a"}},
		{"trailing blanks ignored", "a\nb\n\n", "b\na\n", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			msg, ok := SnapshotAnyOrder(c.want, c.got)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v\n%s", ok, c.ok, msg)
			}
			for _, s := range c.says {
				if !strings.Contains(msg, s) {
					t.Errorf("message lacks %q:\n%s", s, msg)
				}
			}
		})
	}
}
