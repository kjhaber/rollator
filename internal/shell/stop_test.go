package shell

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"
)

func cancelAfter(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// Ctrl-C stops a wait loop, as at a terminal, not just its current sleep.
func TestInterruptStopsALoop(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := mk(t, t.TempDir())
			defer s.Close()
			ctx, cancel := cancelAfter(700 * time.Millisecond)
			defer cancel()
			began := time.Now()
			r, err := s.RunBlock(ctx, "echo before; until false; do sleep 0.2; done; echo never", BlockOpts{})
			if err == nil || errors.As(err, new(*StuckError)) {
				t.Fatalf("err = %v, want an interruption", err)
			}
			if d := time.Since(began); d > 2500*time.Millisecond {
				t.Errorf("took %s", d)
			}
			if out := r.Stdout(); out != "before\n" {
				t.Errorf("stdout %q", out)
			}
			if r.Exit != 130 {
				t.Errorf("exit %d, want 130", r.Exit)
			}
			if got := run(t, s, "echo alive").Stdout(); got != "alive\n" {
				t.Errorf("after: %q", got)
			}
		})
	}
}

// A block can ask for another signal: TERM, or KILL for a stubborn one.
func TestStopWithAnotherSignal(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := mk(t, t.TempDir())
			defer s.Close()
			ctx, cancel := cancelAfter(500 * time.Millisecond)
			defer cancel()
			r, err := s.RunBlock(ctx, "(trap '' INT; exec sleep 30)", BlockOpts{Signal: syscall.SIGKILL})
			if err == nil || errors.As(err, new(*StuckError)) {
				t.Fatalf("err = %v", err)
			}
			if r.Exit != 137 {
				t.Errorf("exit %d, want 137", r.Exit)
			}
			run(t, s, "true")
		})
	}
}

// A command that ignores the signal isn't killed: Run reports it, with its
// pid, and the session stays busy until it ends.
func TestStuckCommandIsReported(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := mk(t, t.TempDir())
			defer s.Close()
			ctx, cancel := cancelAfter(500 * time.Millisecond)
			defer cancel()
			began := time.Now()
			_, err := s.RunBlock(ctx, "(trap '' INT; exec sleep 30)", BlockOpts{})
			var stuck *StuckError
			if !errors.As(err, &stuck) {
				t.Fatalf("err = %v, want a StuckError", err)
			}
			if d := time.Since(began); d > 4*time.Second {
				t.Errorf("took %s", d)
			}
			if len(stuck.Procs) == 0 || !strings.Contains(stuck.Procs[0].Command, "sleep 30") || stuck.Procs[0].PID == 0 {
				t.Fatalf("procs %+v", stuck.Procs)
			}
			if stuck.Signal != syscall.SIGINT {
				t.Errorf("signal %v", stuck.Signal)
			}
			if got := s.Running(); len(got) == 0 || got[0].PID != stuck.Procs[0].PID {
				t.Errorf("Running() = %+v", got)
			}

			// Busy: another block isn't typed over it.
			_, err = s.Run(context.Background(), "echo hi")
			var busy *BusyError
			if !errors.As(err, &busy) || len(busy.Procs) == 0 {
				t.Fatalf("second run: %v", err)
			}

			// Once the person kills it, the session is usable again.
			syscall.Kill(stuck.Procs[0].PID, syscall.SIGKILL)
			deadline := time.Now().Add(5 * time.Second)
			for len(s.Running()) > 0 && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
			}
			if got := run(t, s, "echo back").Stdout(); got != "back\n" {
				t.Errorf("after kill: %q", got)
			}
		})
	}
}

// Signal sends a signal to the running block, as a plan's {interrupt=}
// or the person's K key does.
func TestSignalTheRunningBlock(t *testing.T) {
	for name, mk := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := mk(t, t.TempDir())
			defer s.Close()
			go func() {
				time.Sleep(500 * time.Millisecond)
				s.Signal(syscall.SIGTERM)
			}()
			r, err := s.RunBlock(context.Background(), "sleep 30", BlockOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if r.Exit != 143 {
				t.Errorf("exit %d, want 143", r.Exit)
			}
		})
	}
}
