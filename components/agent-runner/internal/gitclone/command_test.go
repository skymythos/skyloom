package gitclone

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRunOutputDoesNotChangeTotalBudget(t *testing.T) {
	for _, test := range []struct {
		name, script string
		total        time.Duration
		want         error
	}{
		{"active completes", `i=0; while [ "$i" -lt 14 ]; do printf . >&2; i=$((i+1)); sleep 0.1; done`, 4 * time.Second, nil},
		{"silent completes", `sleep 0.25`, 2 * time.Second, nil},
		{"silent reaches total", `sleep 5`, 200 * time.Millisecond, context.DeadlineExceeded},
		{"active reaches total", `while :; do printf .; sleep 0.03; done`, 200 * time.Millisecond, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), test.total)
			defer cancel()
			err := Run(ctx, exec.CommandContext(ctx, "/bin/sh", "-c", test.script), nil, nil)
			if !errors.Is(err, test.want) {
				t.Fatalf("got %v, want %v", err, test.want)
			}
		})
	}
}

func TestRunCancellationStopsDescendants(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "descendant-survived")
	ctx, cancel := context.WithCancel(t.Context())
	command := exec.CommandContext(ctx, "/bin/sh", "-c", `(sleep 0.5; touch "$1") & printf ready; wait`, "sh", marker)
	output := &cancelOnWrite{cancel: cancel}
	err := Run(ctx, command, output, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	// 让后代计划的写入时刻经过；只杀父进程会留下 marker。
	time.Sleep(650 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("descendant outlived cancellation: %v", err)
	}
}

type cancelOnWrite struct{ cancel context.CancelFunc }

func (w *cancelOnWrite) Write(p []byte) (int, error) { w.cancel(); return len(p), nil }
