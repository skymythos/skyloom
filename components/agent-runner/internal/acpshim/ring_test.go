package acpshim_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/acpshim"
)

func TestFrameRingBoundsAndReplay(t *testing.T) {
	t.Parallel()

	if _, err := acpshim.NewFrameRing(0, 100); !errors.Is(err, acpshim.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for zero maxFrames, got %v", err)
	}
	if _, err := acpshim.NewFrameRing(10, 0); !errors.Is(err, acpshim.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for zero maxBytes, got %v", err)
	}

	ring, err := acpshim.NewFrameRing(3, 20)
	if err != nil {
		t.Fatalf("NewFrameRing: %v", err)
	}

	// Empty ring replay at 0 returns empty slice; future ID errors.
	frames, err := ring.ReplayAfter(0)
	if err != nil || len(frames) != 0 {
		t.Fatalf("empty replay failed: frames=%v err=%v", frames, err)
	}
	if _, err := ring.ReplayAfter(1); !errors.Is(err, acpshim.ErrFutureFrameID) {
		t.Fatalf("expected ErrFutureFrameID, got %v", err)
	}

	f1 := ring.Push("stdout", "aaaaaa") // 6B -> id 1
	f2 := ring.Push("stdout", "bbbbbb") // 6B (12B) -> id 2
	f3 := ring.Push("stderr", "cccccc") // 6B (18B) -> id 3
	if f1.FrameID != 1 || f2.FrameID != 2 || f3.FrameID != 3 {
		t.Fatalf("unexpected frame IDs: %d %d %d", f1.FrameID, f2.FrameID, f3.FrameID)
	}

	got, err := ring.ReplayAfter(1)
	if err != nil || len(got) != 2 || got[0].FrameID != 2 || got[1].FrameID != 3 {
		t.Fatalf("ReplayAfter(1) mismatch: got=%+v err=%v", got, err)
	}

	// Push 4th frame pushes out frame 1 due to maxFrames=3 and maxBytes=20.
	ring.Push("stdout", "dddddd") // id 4; oldest now 2
	if _, err := ring.ReplayAfter(0); !errors.Is(err, acpshim.ErrFrameEvicted) {
		t.Fatalf("expected ErrFrameEvicted for 0 when oldest=2, got %v", err)
	}
	got, err = ring.ReplayAfter(1)
	if err != nil || len(got) != 3 || got[0].FrameID != 2 || got[2].FrameID != 4 {
		t.Fatalf("ReplayAfter(1) after eviction mismatch: got=%+v err=%v", got, err)
	}

	// Giant single frame exceeding maxBytes clears retained window cleanly.
	giant := ring.Push("stdout", strings.Repeat("Z", 32)) // id 5, evicted immediately
	if giant.FrameID != 5 {
		t.Fatalf("expected FrameID 5, got %d", giant.FrameID)
	}
	if _, err := ring.ReplayAfter(4); !errors.Is(err, acpshim.ErrFrameEvicted) {
		t.Fatalf("expected ErrFrameEvicted after giant frame, got %v", err)
	}
	caughtUp, err := ring.ReplayAfter(5)
	if err != nil || len(caughtUp) != 0 {
		t.Fatalf("expected caught-up nil slice at 5, got frames=%v err=%v", caughtUp, err)
	}

	// Subsequent small frame after clear reuses ring cleanly without phantom retained frames.
	f6 := ring.Push("stdout", "ok")
	if f6.FrameID != 6 {
		t.Fatalf("expected FrameID 6 after clear, got %d", f6.FrameID)
	}
	afterGiant, err := ring.ReplayAfter(5)
	if err != nil || len(afterGiant) != 1 || afterGiant[0].FrameID != 6 || afterGiant[0].Line != "ok" {
		t.Fatalf("expected single frame 6 after clear, got frames=%+v err=%v", afterGiant, err)
	}
}
