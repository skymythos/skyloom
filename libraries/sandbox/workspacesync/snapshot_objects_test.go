package workspacesync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type snapshotObjectSink struct {
	*transcriptstore.MemoryBlobSink
	readFailure error
	corrupt     bool
	writes      atomic.Int64
}

func (s *snapshotObjectSink) GetSegment(ctx context.Context, key string) (io.ReadCloser, error) {
	if strings.Contains(key, "/checkpoints/objects/") {
		if s.readFailure != nil {
			return nil, s.readFailure
		}
		if s.corrupt {
			return io.NopCloser(bytes.NewReader([]byte("damaged"))), nil
		}
	}
	return s.MemoryBlobSink.GetSegment(ctx, key)
}
func (s *snapshotObjectSink) PutSegment(ctx context.Context, key string, data []byte) error {
	s.writes.Add(1)
	return s.MemoryBlobSink.PutSegment(ctx, key, data)
}

func TestSnapshotRepairsMissingAndCorruptReusedObjects(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	scope := TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "u"}
	original := transcriptstore.NewMemoryBlobSink()
	files := []LocalFile{{Layer: LayerRepositories, RelPath: "a", Content: []byte("first")}, {Layer: LayerArtifacts, RelPath: "b", Content: []byte("other")}, {Layer: LayerInputs, RelPath: "c"}}
	prev, err := NewSnapshotEngine(original).SyncIncremental(ctx, scope, 1, 1, nil, files)
	if err != nil {
		t.Fatal(err)
	}
	sink := &snapshotObjectSink{MemoryBlobSink: transcriptstore.NewMemoryBlobSink()}
	for _, entry := range prev.Manifest.Files {
		if entry.RelPath == "a" {
			continue
		}
		if err := sink.MemoryBlobSink.PutSegment(ctx, entry.ObjectKey, []byte("wrong")); err != nil {
			t.Fatal(err)
		}
	}
	engine := NewSnapshotEngine(sink)
	result, err := engine.SyncIncremental(ctx, scope, 2, 2, &prev.Manifest, files)
	if err != nil || result.UploadedFiles != 3 || result.SkippedFiles != 0 || result.Manifest.ParentID != prev.Manifest.CheckpointID {
		t.Fatalf("repair: %+v, %v", result, err)
	}
	for _, entry := range result.Manifest.Files {
		if _, err := engine.HydrateFile(ctx, entry); err != nil {
			t.Fatalf("hydrate %s: %v", entry.RelPath, err)
		}
	}
	result, err = engine.SyncGitSnapshot(ctx, scope, 3, 3, &result.Manifest, files, strings.Repeat("a", 40), nil)
	if err != nil || result.SkippedFiles != 3 || result.UploadedFiles != 0 || sink.writes.Load() != 5 {
		t.Fatalf("healthy reuse: %+v writes=%d err=%v", result, sink.writes.Load(), err)
	}
}

func TestSnapshotRejectsUnreadableObjectsBeforePublishing(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	scope := TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "u"}
	sink := &snapshotObjectSink{MemoryBlobSink: transcriptstore.NewMemoryBlobSink(), corrupt: true}
	engine := NewSnapshotEngine(sink)
	files := []LocalFile{{Layer: LayerInputs, RelPath: "empty"}}
	if _, err := engine.SyncIncremental(ctx, scope, 1, 1, nil, files); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("corrupt upload: %v", err)
	}
	if keys := sink.Keys(); len(keys) != 1 || !strings.Contains(keys[0], "/objects/") {
		t.Fatalf("published corrupt snapshot: %v", keys)
	}
	sink.corrupt = false
	prev, err := engine.SyncIncremental(ctx, scope, 1, 1, nil, files)
	if err != nil {
		t.Fatal(err)
	}
	writes := sink.writes.Load()
	sink.readFailure = errors.New("temporary read error")
	if _, err := engine.SyncIncremental(ctx, scope, 2, 2, &prev.Manifest, files); !errors.Is(err, sink.readFailure) || sink.writes.Load() != writes {
		t.Fatalf("transient read modified stored snapshot: %d, %v", sink.writes.Load(), err)
	}
	sink.readFailure = nil
	sink.corrupt = true
	if _, err := engine.SyncIncremental(ctx, scope, 2, 2, &prev.Manifest, files); !errors.Is(err, ErrDigestMismatch) || sink.writes.Load() != writes+1 {
		t.Fatalf("failed repair: %d, %v", sink.writes.Load(), err)
	}
}

func TestSnapshotObjectBatchCancelsAndPreservesOrder(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	scope := TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "u"}
	sink := &snapshotObjectSink{MemoryBlobSink: transcriptstore.NewMemoryBlobSink()}
	engine := NewSnapshotEngine(sink)
	files := make([]LocalFile, 75)
	for i := range files {
		files[i] = LocalFile{Layer: LayerRepositories, RelPath: fmt.Sprintf("f%d", i), Content: []byte{byte(i)}}
	}
	prev, err := engine.SyncIncremental(ctx, scope, 1, 1, nil, files)
	if err != nil || len(prev.Manifest.Files) != 75 {
		t.Fatalf("capture: %v", err)
	}
	for i := 1; i < len(files); i++ {
		if prev.Manifest.Files[i-1].ObjectKey >= prev.Manifest.Files[i].ObjectKey {
			t.Fatal("unsorted manifest")
		}
	}
	cancel()
	_, err = engine.SyncIncremental(ctx, scope, 2, 2, &prev.Manifest, files)
	if !errors.Is(err, context.Canceled) || sink.writes.Load() != 76 {
		t.Fatalf("canceled capture: %d, %v", sink.writes.Load(), err)
	}
}

type delayedSnapshotSink struct {
	*transcriptstore.MemoryBlobSink
	active, peak atomic.Int64
}

func (s *delayedSnapshotSink) GetSegment(ctx context.Context, key string) (io.ReadCloser, error) {
	n := s.active.Add(1)
	defer s.active.Add(-1)
	for peak := s.peak.Load(); peak < n; peak = s.peak.Load() {
		if s.peak.CompareAndSwap(peak, n) {
			break
		}
	}
	delay := time.Second
	if strings.HasSuffix(key, "/f00") {
		delay *= 4
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(delay):
		return s.MemoryBlobSink.GetSegment(ctx, key)
	}
}

func TestSnapshotVerificationBoundsAndSharesWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sink := &delayedSnapshotSink{MemoryBlobSink: transcriptstore.NewMemoryBlobSink()}
		files := make([]LocalFile, 2*maxConcurrentSnapshotObjects)
		for i := range files {
			files[i] = LocalFile{Layer: LayerInputs, RelPath: fmt.Sprintf("f%02d", i)}
		}
		scope := TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "u"}
		start := time.Now()
		result, err := NewSnapshotEngine(sink).SyncIncremental(t.Context(), scope, 1, 1, nil, files)
		if err != nil || result.UploadedFiles != len(files) || sink.active.Load() != 0 || sink.peak.Load() != maxConcurrentSnapshotObjects {
			t.Fatalf("uploaded=%d peak=%d active=%d err=%v", result.UploadedFiles, sink.peak.Load(), sink.active.Load(), err)
		}
		// 第一个慢请求不能阻塞后续排队的快请求。
		if elapsed := time.Since(start); elapsed != 4*time.Second {
			t.Fatalf("slow file stalled unrelated uploads: %v", elapsed)
		}
	})
}
