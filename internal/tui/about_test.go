package tui

import "testing"

// A release build stamps the tag in; Help and --version must show that,
// not the local "dev <commit>" fallback.
func TestReleaseVersionStamp(t *testing.T) {
	prev := releaseVersion
	t.Cleanup(func() { releaseVersion = prev })

	SetReleaseVersion("v1.2.3")
	if got := Version(); got != "v1.2.3" {
		t.Fatalf("Version() = %q, want v1.2.3", got)
	}

	SetReleaseVersion("dev")
	if got := Version(); got == "v1.2.3" {
		t.Fatalf("unstamped Version() = %q, still the release stamp", got)
	}
}
