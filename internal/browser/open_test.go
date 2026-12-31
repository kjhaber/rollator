package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// $ROLLATOR_OPEN replaces the desktop's opener, given the target as one
// argument however it's spelled.
func TestSystemOpenUsesRollatorOpen(t *testing.T) {
	dir := t.TempDir()
	got := filepath.Join(dir, "got")
	script := filepath.Join(dir, "opener")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' \"$1\" > \""+got+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROLLATOR_OPEN", script)
	target := "http://127.0.0.1:8000/a b?x='1'&y=$HOME"
	if err := SystemOpen(target); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(got); err == nil && len(b) > 0 {
			if string(b) != target {
				t.Fatalf("opened %q, want %q", b, target)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the opener never ran")
}

func TestSystemOpenReportsMissingOpener(t *testing.T) {
	t.Setenv("ROLLATOR_OPEN", filepath.Join(t.TempDir(), "no-such-opener"))
	err := SystemOpen("http://x/")
	if err == nil || !strings.Contains(err.Error(), "no-such-opener") {
		t.Fatalf("err = %v", err)
	}
}
