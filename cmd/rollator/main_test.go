package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The example plan must stay green: it is the format's showcase.
func TestExamplePlan(t *testing.T) {
	for _, tool := range []string{"jq", "curl", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("needs %s", tool)
		}
	}
	report := filepath.Join(t.TempDir(), "report.json")
	var out, errOut bytes.Buffer
	code := run([]string{"run", "-C", "../..", "--report-json", report, "../../examples/kv-demo.md"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
	}

	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Summary map[string]int `json:"summary"`
		Steps   []struct {
			ID, Status string
		} `json:"steps"`
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	// One of each kind of step the format has.
	for status, n := range map[string]int{"unchecked": 1, "manual": 1, "skipped": 1} {
		if rep.Summary[status] != n {
			t.Errorf("%s steps = %d, want %d (summary %v)", status, rep.Summary[status], n, rep.Summary)
		}
	}
	if strings.Contains(string(b), "s3cr3t-demo-token") {
		t.Error("the demo token leaked into the report")
	}

	// --strict holds unchecked and manual steps against the run.
	if code := run([]string{"run", "-C", "../..", "--strict", "../../examples/kv-demo.md"}, &out, &errOut); code != 1 {
		t.Errorf("strict exit = %d, want 1", code)
	}
}

func TestListAndBadPlan(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"list", "../../examples/kv-demo.md"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "excludeFromRunAll") {
		t.Fatalf("list: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	bad := filepath.Join(t.TempDir(), "bad.md")
	os.WriteFile(bad, []byte("# x\n\n## 1\n\n```assert\nexit 0\n```\n"), 0o644)
	errOut.Reset()
	if code := run([]string{"run", bad}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "bad.md:5") {
		t.Fatalf("bad plan: exit %d, stderr %q", code, errOut.String())
	}
}
