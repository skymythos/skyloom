package engine

import (
	"context"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

func resolveOpTarget(op compactionOp, l1ByID map[string]store.Document) (string, uint64, []store.SupersedeLink) {
	newID := uuid.NewString()
	switch op.Action {
	case "update":
		if old, exists := l1ByID[op.TargetID]; exists {
			return old.ID, old.Revision, nil
		}
	case "supersede":
		if old, exists := l1ByID[op.TargetID]; exists {
			return newID, 0, []store.SupersedeLink{{
				OldDocID:         old.ID,
				ExpectedRevision: old.Revision,
				NewDocID:         newID,
			}}
		}
	}
	return newID, 0, nil
}

func buildCoreConsensusUpsert(
	req CompactRequest,
	coreDoc *store.Document,
	consensusAppend string,
	revState store.ReviewState,
) (store.UpsertCommand, bool) {
	appendText := strings.TrimSpace(consensusAppend)
	if appendText == "" || revState != store.ReviewNone {
		return store.UpsertCommand{}, false
	}
	var oldBody, coreID string
	var expectedRev uint64
	if coreDoc != nil {
		oldBody, coreID, expectedRev = coreDoc.BodyMarkdown, coreDoc.ID, coreDoc.Revision
	}
	sec := store.ParseCoreSections(oldBody)
	if sec.Consensus != "" {
		sec.Consensus += "\n" + appendText
	} else {
		sec.Consensus = appendText
	}
	newBody := store.RenderCorePersisted(sec)
	if err := store.ValidateCoreMutation(oldBody, newBody, true); err != nil {
		return store.UpsertCommand{}, false
	}
	return store.UpsertCommand{
		Scope:            req.Scope,
		ExpectedRevision: expectedRev,
		Actor:            req.Actor,
		Event:            "COMPACT_CORE_CONSENSUS",
		Document: store.Document{
			ID:           coreID,
			Level:        store.LevelCore,
			VirtualPath:  "MEMORY.md",
			Type:         store.TypeInstruction,
			Status:       store.StatusActive,
			Enabled:      true,
			Pinned:       true,
			BodyMarkdown: newBody,
		},
	}, true
}

func (e *Engine) commitCompactionBatch(ctx context.Context, batch store.BatchCommit) (store.BatchResult, error) {
	if txStore, ok := e.store.(store.TransactionalStore); ok {
		return txStore.CommitBatch(ctx, batch)
	}
	var out store.BatchResult
	for _, cmd := range batch.Upserts {
		saved, err := e.store.Upsert(ctx, cmd)
		if err != nil {
			return store.BatchResult{}, err
		}
		out.Documents = append(out.Documents, saved)
	}
	return out, nil
}

// RunHygiene 归档超过指定天数未再召回的活跃非锁定记忆，释放热检索空间。
func (e *Engine) RunHygiene(ctx context.Context, retentionDays, limit int) (int, error) {
	tracker, ok := e.store.(store.AccessTracker)
	if !ok {
		return 0, nil
	}
	if retentionDays <= 0 {
		retentionDays = 90
	}
	cutoff := e.clock().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	return tracker.ArchiveStaleDocs(ctx, cutoff, limit)
}

func (e *Engine) isDebounced(key string) bool {
	if val, ok := e.lastRun.Load(key); ok {
		return e.clock().Sub(val.(time.Time)) < e.debounce
	}
	return false
}

func (e *Engine) acquireSem(ctx context.Context) error {
	select {
	case e.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) lockForScope(key string) *sync.Mutex {
	val, _ := e.scopeMu.LoadOrStore(key, &sync.Mutex{})
	return val.(*sync.Mutex)
}

func (e *Engine) tryPGAdvisoryLock(ctx context.Context, key string) (func(), bool) {
	if e.pool == nil {
		return func() {}, true
	}
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		return func() {}, false
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	lockKey := int64(h.Sum64() & 0x7fffffffffffffff)
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&locked); err != nil || !locked {
		conn.Release()
		return func() {}, false
	}
	unlockCtx := context.WithoutCancel(ctx)
	return func() {
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", lockKey)
		conn.Release()
	}, true
}
