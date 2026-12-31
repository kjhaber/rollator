package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// execDemo is a small plan: two command blocks with checks and guidance
// that must not be printed, a named step, and a manual step.
func execDemo(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "demo.md")
	src := "# T\n\n" +
		"## Setup\n\n" +
		"```sh\n" +
		"export RESULT=from-setup\n" +
		"cd " + shellSingle(dir) + "\n" +
		"cat <<'EOF'\n" +
		"hello-from-exec\n" +
		"EOF\n" +
		"```\n\n" +
		"```expect\nEXPECT_SENTINEL\n```\n\n" +
		"```assert\nASSERT_SENTINEL\n```\n\n" +
		"```if-fails\nIFFAILS_SENTINEL\n```\n\n" +
		"## 2. Next commands\n\n" +
		"```sh {name=next-commands timeout=1s}\n" +
		"echo NEXT_COMMAND\n" +
		"```\n\n" +
		"## 3. The owner approves\n\n" +
		"```sh {name=the-owner-approves-through-the-ui}\n" +
		"true\n" +
		"```\n\n" +
		"## Browse\n\n" +
		"A manual step: look, don't run.\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func shellSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func evalScript(t *testing.T, shell, script string) string {
	t.Helper()
	cmd := exec.Command(shell, "-c", `eval "$(cat)"; printf 'RESULT:%s\nPWD:%s\n' "${RESULT-}" "$PWD"`)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s eval: %v\n%s", shell, err, out)
	}
	return string(out)
}

// exec prints command blocks for the current shell to eval, and runs nothing.
func TestExecPrintsStepForEval(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	path := filepath.Join(dir, "demo.md")
	src := "# T\n\n## Setup\n\n```sh\ntouch " + shellSingle(marker) + "\nexport RESULT=from-setup\ncd " + shellSingle(dir) + "\ncat <<'EOF'\nhello-from-exec\nEOF\n```\n\n```expect\nEXPECT_SENTINEL\n```\n\n```assert\nASSERT_SENTINEL\n```\n\n```if-fails\nIFFAILS_SENTINEL\n```\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"exec", path, "--step", "setup"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr %q", errOut.String())
	}
	got := out.String()
	for _, leak := range []string{"EXPECT_SENTINEL", "ASSERT_SENTINEL", "IFFAILS_SENTINEL", "timeout="} {
		if strings.Contains(got, leak) {
			t.Errorf("output contains %s:\n%s", leak, got)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("exec ran the step's commands")
	}

	for _, shell := range []string{"bash", "zsh"} {
		text := evalScript(t, shell, got)
		if !strings.Contains(text, "hello-from-exec") {
			t.Errorf("%s eval output:\n%s", shell, text)
		}
		if !strings.Contains(text, "RESULT:from-setup") {
			t.Errorf("%s did not keep the assignment:\n%s", shell, text)
		}
		if !strings.Contains(text, "PWD:"+dir) {
			t.Errorf("%s did not keep the directory:\n%s", shell, text)
		}
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("eval did not run the commands")
	}
}

// --step repeats, in the order given, before or after the file.
func TestExecRepeatableSteps(t *testing.T) {
	dir := t.TempDir()
	path := execDemo(t, dir)

	var out, errOut bytes.Buffer
	if code := run([]string{"exec", "--step", "setup", "--step", "next", path}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	setupAt := strings.Index(out.String(), "from-setup")
	nextAt := strings.Index(out.String(), "NEXT_COMMAND")
	if setupAt < 0 || nextAt < 0 || setupAt > nextAt {
		t.Fatalf("order:\n%s", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"exec", path, "--step=next", "--step", "set"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	// "set" is a prefix of setup. next was asked first.
	if nextAt, setupAt = strings.Index(out.String(), "NEXT_COMMAND"), strings.Index(out.String(), "from-setup"); nextAt < 0 || setupAt < 0 || nextAt > setupAt {
		t.Fatalf("prefix order:\n%s", out.String())
	}

	// A whole name that is longer than the id.
	out.Reset()
	errOut.Reset()
	if code := run([]string{"exec", path, "--step", "the-owner-approves-through-the-ui"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "true") {
		t.Fatalf("name ref: exit %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestExecErrors(t *testing.T) {
	dir := t.TempDir()
	path := execDemo(t, dir)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown", []string{"exec", path, "--step", "no-such-step"}, `no step matches --step "no-such-step"`},
		{"manual", []string{"exec", path, "--step", "browse"}, "no commands"},
		{"manual among others", []string{"exec", path, "--step", "setup", "--step", "browse"}, "no commands"},
		{"no step", []string{"exec", path}, "--step"},
		{"missing value", []string{"exec", path, "--step"}, "--step"},
		{"missing file", []string{"exec", filepath.Join(dir, "missing.md"), "--step", "setup"}, "missing.md"},
		{"two files", []string{"exec", path, path, "--step", "setup"}, "one demo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(c.args, &out, &errOut)
			if code == 0 {
				t.Fatalf("exit 0, want failure\n%s", out.String())
			}
			if out.Len() != 0 {
				t.Errorf("stdout %q, want no code", out.String())
			}
			if !strings.Contains(errOut.String(), c.want) {
				t.Errorf("stderr %q, want %q", errOut.String(), c.want)
			}
		})
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"exec", "--help"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "zsh") {
		t.Fatalf("help: exit %d\n%s%s", code, out.String(), errOut.String())
	}
}

// Printing a step is a new output path: a redact variable's value must not
// appear. The config step's source only names the variable.
func TestExecDoesNotLeakDemoToken(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"exec", "../../examples/kv-demo.md", "--step", "config"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "s3cr3t-demo-token") || strings.Contains(errOut.String(), "s3cr3t-demo-token") {
		t.Fatalf("token leaked:\n%s%s", out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "kv config") {
		t.Fatalf("stdout %q", out.String())
	}
}

func TestCompleteSteps(t *testing.T) {
	dir := t.TempDir()
	path := execDemo(t, dir)
	var out, errOut bytes.Buffer
	if code := run([]string{"__complete-steps", path}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr %q", errOut.String())
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	got := map[string]string{}
	for _, l := range lines {
		id, title, ok := strings.Cut(l, "\t")
		if !ok || id == "" || strings.Contains(title, "\t") {
			t.Fatalf("line %q", l)
		}
		if _, dup := got[id]; dup {
			t.Errorf("duplicate %q", id)
		}
		got[id] = title
	}
	for _, id := range []string{"setup", "next", "next-commands", "the", "the-owner-approves-through-the-ui", "browse"} {
		if _, ok := got[id]; !ok {
			t.Errorf("missing %q in %v", id, got)
		}
	}
	if got["the"] != "3. The owner approves" || got["next"] != "2. Next commands" {
		t.Errorf("titles %v", got)
	}
	if strings.Contains(out.String(), "s3cr3t") || strings.Contains(out.String(), "EXPECT_SENTINEL") {
		t.Errorf("listing leaked body:\n%s", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"__complete-steps", filepath.Join(dir, "missing.md")}, &out, &errOut); code == 0 || out.Len() != 0 {
		t.Fatalf("missing: exit %d stdout %q", code, out.String())
	}

	// Hidden: the public usage names completion, not the helper.
	out.Reset()
	errOut.Reset()
	run([]string{}, &out, &errOut)
	if strings.Contains(errOut.String(), "__complete-steps") {
		t.Errorf("usage lists the hidden helper:\n%s", errOut.String())
	}
	if !strings.Contains(errOut.String(), "rollator exec") || !strings.Contains(errOut.String(), "rollator completion") {
		t.Errorf("usage:\n%s", errOut.String())
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run([]string{"completion", shell}, &out, &errOut); code != 0 {
				t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
			}
			if errOut.Len() != 0 {
				t.Errorf("stderr %q", errOut.String())
			}
			if !strings.Contains(out.String(), "__complete-steps") {
				t.Errorf("%s script does not ask rollator for steps:\n%s", shell, out.String())
			}
			if !strings.Contains(out.String(), "--report-md") {
				t.Errorf("%s script does not offer --report-md", shell)
			}
			syntaxCheck(t, shell, out.String())
		})
	}
	if _, err := exec.LookPath("fish"); err == nil {
		t.Run("fish", func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run([]string{"completion", "fish"}, &out, &errOut); code != 0 {
				t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
			}
			if !strings.Contains(out.String(), "__complete-steps") {
				t.Fatalf("script:\n%s", out.String())
			}
			syntaxCheck(t, "fish", out.String())
		})
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"completion", "ksh"}, &out, &errOut); code == 0 || out.Len() != 0 || !strings.Contains(errOut.String(), "bash") {
		t.Fatalf("ksh: exit %d\n%s%s", code, out.String(), errOut.String())
	}
}

func syntaxCheck(t *testing.T, shell, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(shell, "-n", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s -n: %v\n%s", shell, err, out)
	}
}

// The bash script offers step ids from rollator __complete-steps.
func TestBashCompletionOffersSteps(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("needs bash")
	}
	var script bytes.Buffer
	if code := run([]string{"completion", "bash"}, &script, &bytes.Buffer{}); code != 0 {
		t.Fatal(script.String())
	}
	dir := t.TempDir()
	demo := filepath.Join(dir, "demo.md")
	if err := os.WriteFile(demo, []byte("# x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "rollator")
	fakeSrc := "#!/bin/bash\n" +
		"if [[ \"$1\" == __complete-steps ]]; then\n" +
		"  printf '%s\\t%s\\n' alpha 'Alpha step' beta 'Beta step'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	if err := os.WriteFile(fake, []byte(fakeSrc), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `
eval "$SCRIPT"
COMP_WORDS=("$FAKE" exec "$DEMO" --step "")
COMP_CWORD=4
_rollator
printf '%s\n' "${COMPREPLY[@]}"
`)
	cmd.Env = append(os.Environ(), "SCRIPT="+script.String(), "FAKE="+fake, "DEMO="+demo)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("completion: %v\n%s", err, out)
	}
	got := string(out)
	if !strings.Contains(got, "alpha") || !strings.Contains(got, "beta") {
		t.Fatalf("COMPREPLY:\n%s", got)
	}
}

// The zsh script loads under compinit and offers the same step listing.
func TestZshCompletionOffersSteps(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("needs zsh")
	}
	var script bytes.Buffer
	if code := run([]string{"completion", "zsh"}, &script, &bytes.Buffer{}); code != 0 {
		t.Fatal(script.String())
	}
	dir := t.TempDir()
	demo := filepath.Join(dir, "demo.md")
	if err := os.WriteFile(demo, []byte("# x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "rollator")
	fakeSrc := "#!/bin/zsh\n" +
		"if [[ \"$1\" == __complete-steps ]]; then\n" +
		"  printf '%s\\t%s\\n' alpha 'Alpha step' beta 'Beta step'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	if err := os.WriteFile(fake, []byte(fakeSrc), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("zsh", "-f", "-c", `
autoload -Uz compinit
compinit -u
eval "$SCRIPT"
words=("$FAKE" exec "$DEMO" --step "")
CURRENT=5
compadd() { print -r -- "$*"; }
_rollator
`)
	cmd.Env = append(os.Environ(),
		"SCRIPT="+script.String(),
		"FAKE="+fake,
		"DEMO="+demo,
		"HOME="+dir,
		"ZDOTDIR="+dir,
		"ZSH_COMPDUMP="+filepath.Join(dir, "zcompdump"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("completion: %v\n%s", err, out)
	}
	got := string(out)
	if !strings.Contains(got, "alpha") || !strings.Contains(got, "beta") {
		t.Fatalf("compadd:\n%s", got)
	}
}
