package workspacesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// 新对象要完成写入和回读两次往返。限制每次快照的并发量，避免随文件数创建协程。
const maxConcurrentSnapshotObjects = 12

type fileUpload struct {
	entry   FileEntry
	content []byte
	reuse   bool
}

func (e *SyncEngine) workspaceFileEntry(scope TenantScope, file LocalFile) (FileEntry, error) {
	sum := sha256.Sum256(file.Content)
	digest := hex.EncodeToString(sum[:])
	key, err := fileKey(scope, file.Layer, file.RelPath, digest, e.immutable)
	if err != nil {
		return FileEntry{}, err
	}
	clean, err := CleanRelativePath(file.RelPath)
	if err != nil {
		return FileEntry{}, err
	}
	return FileEntry{Layer: file.Layer, RelPath: clean, ObjectKey: key, SHA256: digest, SizeBytes: int64(len(file.Content))}, nil
}

func (e *SyncEngine) storeFiles(ctx context.Context, files []fileUpload) error {
	if e.immutable {
		return e.storeSnapshotFiles(ctx, files)
	}
	for _, file := range files {
		if file.reuse {
			continue
		}
		if err := e.blobs.PutSegment(ctx, file.entry.ObjectKey, file.content); err != nil {
			return err
		}
	}
	return nil
}

func (e *SyncEngine) storeSnapshotFiles(ctx context.Context, files []fileUpload) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var workers sync.WaitGroup
	var next atomic.Uint64
	for range min(len(files), maxConcurrentSnapshotObjects) {
		workers.Go(func() {
			for ctx.Err() == nil {
				i := next.Add(1) - 1
				if i >= uint64(len(files)) {
					return
				}
				if err := e.storeSnapshotObject(ctx, &files[i]); err != nil {
					cancel(fmt.Errorf("verify workspace snapshot object: %w", err))
					return
				}
			}
		})
	}
	workers.Wait()
	return context.Cause(ctx)
}

func (e *SyncEngine) storeSnapshotObject(ctx context.Context, file *fileUpload) error {
	if file.reuse {
		err := e.verifySnapshotObject(ctx, file.entry)
		if !errors.Is(err, transcriptstore.ErrObjectNotFound) && !errors.Is(err, ErrDigestMismatch) {
			return err
		}
		file.reuse = false
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.blobs.PutSegment(ctx, file.entry.ObjectKey, file.content); err != nil {
		return err
	}
	return e.verifySnapshotObject(ctx, file.entry)
}

func (e *SyncEngine) verifySnapshotObject(ctx context.Context, entry FileEntry) error {
	body, err := e.blobs.GetSegment(ctx, entry.ObjectKey)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(body, entry.SizeBytes+1))
	if err != nil {
		return err
	}
	if size != entry.SizeBytes || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 {
		return ErrDigestMismatch
	}
	return nil
}
