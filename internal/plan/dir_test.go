package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDemosInListsOnlyTopLevelMarkdown(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.md", "# Beta\n\n## 1. One\n\n```sh\ntrue\n```\n")
	write("a.md", "# Alpha\n\n## Setup\n\n```sh\ntrue\n```\n\n## 1. Two\n\n```sh\ntrue\n```\n")
	write("broken.md", "# Broken\n\n## 1. Nope\n\n```assert\nexit 0\n```\n")
	write("empty.md", "# Just a title\n\nProse, no steps.\n")
	write("notes.txt", "# Not markdown\n\n## 1. Skip\n\n```sh\ntrue\n```\n")
	write("Demo.MD", "# Upper\n\n## 1. Skip\n\n```sh\ntrue\n```\n")
	write(".hidden.md", "# Hidden\n\n## 1. Skip\n\n```sh\ntrue\n```\n")
	write("nested/inner.md", "# Nested\n\n## 1. Skip\n\n```sh\ntrue\n```\n")
	if err := os.Mkdir(filepath.Join(dir, "dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("dir.md/inside.md", "# Inside\n\n## 1. Skip\n\n```sh\ntrue\n```\n")
	if err := os.Symlink("a.md", filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing.md", filepath.Join(dir, "gone.md")); err != nil {
		t.Fatal(err)
	}
	unread := filepath.Join(dir, "unread.md")
	write("unread.md", "# Unread\n\n## 1. One\n\n```sh\ntrue\n```\n")
	if err := os.Chmod(unread, 0); err != nil {
		t.Fatal(err)
	}

	got, err := DemosIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]File{}
	for _, f := range got {
		names = append(names, f.Name)
		byName[f.Name] = f
	}
	want := []string{"a.md", "b.md", "broken.md", "empty.md", "link.md", "unread.md"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("files = %v, want %v", names, want)
	}

	a := byName["a.md"]
	if a.Title != "Alpha" || a.Steps != 2 || a.Err != nil {
		t.Fatalf("a.md = %+v", a)
	}
	if a.StepsLabel() != "2 steps" {
		t.Fatalf("StepsLabel = %q", a.StepsLabel())
	}
	b := byName["b.md"]
	if b.Title != "Beta" || b.Steps != 1 || b.StepsLabel() != "1 step" {
		t.Fatalf("b.md = %+v label %q", b, b.StepsLabel())
	}
	if byName["link.md"].Title != "Alpha" || byName["link.md"].Steps != 2 {
		t.Fatalf("symlink = %+v", byName["link.md"])
	}
	if byName["empty.md"].Err != nil || byName["empty.md"].Steps != 0 || byName["empty.md"].Title != "Just a title" {
		t.Fatalf("empty.md = %+v", byName["empty.md"])
	}
	if byName["broken.md"].Err == nil || !strings.Contains(byName["broken.md"].Err.Error(), "assert block has no command block before it") {
		t.Fatalf("broken.md err = %v", byName["broken.md"].Err)
	}
	if byName["unread.md"].Err == nil || !strings.Contains(byName["unread.md"].Err.Error(), "permission denied") {
		t.Fatalf("unread.md err = %v", byName["unread.md"].Err)
	}
	for _, f := range got {
		if strings.Contains(f.Title, "Nested") || strings.Contains(f.Title, "Hidden") || strings.Contains(f.Title, "Inside") || strings.Contains(f.Title, "Upper") {
			t.Fatalf("listed %s (%s), which is outside the directory's own *.md files", f.Name, f.Title)
		}
	}
}

func TestDemosInMissingDirectory(t *testing.T) {
	_, err := DemosIn(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("missing directory returned no error")
	}
}
