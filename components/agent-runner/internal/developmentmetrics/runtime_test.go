package developmentmetrics

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestCPUUtilizationUsesEnvironmentAllocation(t *testing.T) {
	start := time.Unix(100, 0)
	previous := sample{at: start, cpuSeconds: 10}
	current := sample{at: start.Add(2 * time.Second), cpuSeconds: 11}
	if got := cpuUtilization(previous, current, 2); got != .25 {
		t.Fatalf("cpu utilization = %v, want .25", got)
	}
}

func TestCPUUtilizationClampsInvalidAndBurstValues(t *testing.T) {
	start := time.Unix(100, 0)
	if got := cpuUtilization(sample{at: start, cpuSeconds: 10}, sample{at: start, cpuSeconds: 20}, 1); got != 0 {
		t.Fatalf("zero elapsed utilization = %v", got)
	}
	if got := cpuUtilization(sample{at: start, cpuSeconds: 10}, sample{at: start.Add(time.Second), cpuSeconds: 20}, 1); got != 1 {
		t.Fatalf("burst utilization = %v, want 1", got)
	}
}

func TestStartWithSamplerPopulatesRingBufferWithoutOTel(t *testing.T) {
	var calls atomic.Int64
	baseTime := time.Unix(1000, 0).UTC()
	runtime, err := startWithSampler(t.Context(), Config{
		Enabled:       true,
		ExportOTel:    false,
		UserID:        "alice",
		EnvironmentID: "dev-1",
		CPUMillis:     2000,
		Interval:      20 * time.Millisecond,
	}, func(_ time.Time) (sample, error) {
		n := calls.Add(1)
		return sample{
			at:           baseTime.Add(time.Duration(n) * time.Second),
			cpuSeconds:   float64(n) * 0.5,
			memoryBytes:  64 * (1 << 20),
			storageBytes: 3 * gibBytes,
		}, nil
	})
	if err != nil {
		t.Fatalf("startWithSampler() error = %v", err)
	}
	defer func() { _ = runtime.Shutdown(context.Background()) }()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		snap := runtime.Snapshot()
		if len(snap.Points) >= 2 {
			if snap.StorageUsedBytes != 3*gibBytes {
				t.Fatalf("storageUsedBytes = %d, want %d", snap.StorageUsedBytes, 3*gibBytes)
			}
			pt := snap.Points[len(snap.Points)-1]
			if pt.CPUUsedMillis != 500 || pt.MemoryUsedBytes != 64*(1<<20) {
				t.Fatalf("unexpected point %+v", pt)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected >= 2 points in snapshot, got %d", len(runtime.Snapshot().Points))
}

func TestRingBufferCapsAtMaxHistoryPoints(t *testing.T) {
	runtime := &Runtime{}
	start := time.Unix(2000, 0).UTC()
	for i := range maxHistoryPoints + 15 {
		runtime.recordSample(sample{
			at:           start.Add(time.Duration(i) * time.Second),
			memoryBytes:  int64(i + 1),
			storageBytes: 100,
		}, true, 0.5, 1000)
	}
	snap := runtime.Snapshot()
	if len(snap.Points) != maxHistoryPoints {
		t.Fatalf("points len = %d, want %d", len(snap.Points), maxHistoryPoints)
	}
	if snap.Points[0].MemoryUsedBytes != 16 {
		t.Fatalf("oldest retained point memory = %d, want 16", snap.Points[0].MemoryUsedBytes)
	}
}

func TestSumDirectoryBytesDeduplicatesHardlinks(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "a.bin")
	if err := os.WriteFile(primary, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(primary, filepath.Join(root, "b.bin")); err != nil {
		t.Fatal(err)
	}
	if got := sumDirectoryBytes([]string{root}, 100); got != 4096 {
		t.Fatalf("sumDirectoryBytes() = %d, want 4096", got)
	}
}

func TestMountRequiresDirectoryWalkForSharedAndSubdirMounts(t *testing.T) {
	mountInfo := "" +
		"2589 1 0:50 / / rw,relatime - overlay overlay rw\n" +
		"2650 2589 0:364 / /workspace rw,relatime - nfs4 192.168.49.10:/pvc/workspace rw,vers=4.1\n" +
		"2660 2589 8:16 /var/lib/rancher/k3s/storage/pvc-local /local rw,relatime - ext4 /dev/sdb1 rw\n" +
		"2670 2589 8:32 / /block-pvc rw,relatime - ext4 /dev/sdc rw\n"
	if !mountRequiresDirectoryWalk(mountInfo, "/workspace") {
		t.Fatal("expected nfs4 mount to require directory walk even with storageQuotaBytes == 0")
	}
	if !mountRequiresDirectoryWalk(mountInfo, "/local/project") {
		t.Fatal("expected local-path subdir bind mount to require directory walk")
	}
	if mountRequiresDirectoryWalk(mountInfo, "/block-pvc") {
		t.Fatal("expected dedicated ext4 block PVC not to require directory walk")
	}
}

func TestParseCgroupCPUMax(t *testing.T) {
	if got := parseCgroupCPUMax("400000 100000\n"); got != 4000 {
		t.Fatalf("parseCgroupCPUMax(400000 100000) = %d, want 4000", got)
	}
	if got := parseCgroupCPUMax("max 100000\n"); got != 0 {
		t.Fatalf("parseCgroupCPUMax(max) = %d, want 0", got)
	}
}
