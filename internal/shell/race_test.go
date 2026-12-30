package shell

import (
	"context"
	"testing"
	"time"
)

// Ctrl-C at any moment, even as the block starts, stops it, and leaves the
// shell free.
func TestInterruptAtAnyMoment(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := mk(t, t.TempDir())
			defer s.Close()
			for _, after := range []time.Duration{0, time.Millisecond, 5 * time.Millisecond, 20 * time.Millisecond, 100 * time.Millisecond} {
				ctx, cancel := context.WithTimeout(context.Background(), after)
				_, err := s.RunBlock(ctx, "sleep 30", BlockOpts{})
				cancel()
				if err == nil {
					t.Fatalf("after %s: no error", after)
				}
				if _, ok := err.(*StuckError); ok {
					t.Fatalf("after %s: %v", after, err)
				}
				if got := run(t, s, "echo free").Stdout(); got != "free\n" {
					t.Fatalf("after %s: %q", after, got)
				}
			}
		})
	}
}
