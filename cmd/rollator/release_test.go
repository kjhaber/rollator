package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type workflow struct {
	Jobs map[string]struct {
		Needs yaml.Node `yaml:"needs"`
		Steps []struct {
			Uses string `yaml:"uses"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// A tagged release publishes only after the whole suite passes on that
// commit: `make all`, with tmux installed so the end-to-end tests run
// rather than skip.
func TestReleaseRunsTestsBeforePublishing(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf workflow
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}

	var testJob, publishJob string
	for name, job := range wf.Jobs {
		for _, s := range job.Steps {
			if strings.Contains(s.Run, "make all") {
				testJob = name
			}
			if strings.HasPrefix(s.Uses, "goreleaser/goreleaser-action") {
				publishJob = name
			}
		}
	}
	if testJob == "" {
		t.Fatal("no job runs `make all`")
	}
	if publishJob == "" {
		t.Fatal("no job runs goreleaser")
	}
	if testJob == publishJob {
		t.Fatalf("job %q tests and publishes; publishing belongs in its own job that needs the tests", testJob)
	}

	var needs []string
	switch n := wf.Jobs[publishJob].Needs; n.Kind {
	case yaml.ScalarNode:
		needs = []string{n.Value}
	case yaml.SequenceNode:
		n.Decode(&needs)
	}
	if !slices.Contains(needs, testJob) {
		t.Errorf("publish job %q needs %v, want it to need %q", publishJob, needs, testJob)
	}

	tmux := false
	for _, s := range wf.Jobs[testJob].Steps {
		if strings.Contains(s.Run, "tmux") {
			tmux = true
		}
	}
	if !tmux {
		t.Errorf("test job %q doesn't install tmux, so the end-to-end suite would skip", testJob)
	}
}
