package engine

import (
	"container/list"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultCoreCacheTTL  = 15 * time.Second
	defaultCoreCacheCap  = 512
	pgInvalidationChName = "fusion_memory_core_invalidation"
)

type cachedCore struct {
	key            string
	rendered       string
	rawBody        string
	docID          string
	revision       uint64
	virtualIndexes map[string]string
	loadedAt       time.Time
}

// CoreCache 为 L0（MEMORY.md）提供 15s 短 TTL LRU 缓存与会话 Revision Read-Your-Own-Writes 校验。
type CoreCache struct {
	mu    sync.Mutex
	ttl   time.Duration
	cap   int
	clock func() time.Time
	items map[string]*list.Element
	lru   *list.List
}

// NewCoreCache 构造 L0 内存短缓存实例。
func NewCoreCache(ttl time.Duration, capacity int, clock func() time.Time) *CoreCache {
	if ttl <= 0 {
		ttl = defaultCoreCacheTTL
	}
	if capacity <= 0 {
		capacity = defaultCoreCacheCap
	}
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	return &CoreCache{
		ttl:   ttl,
		cap:   capacity,
		clock: clock,
		items: make(map[string]*list.Element, capacity),
		lru:   list.New(),
	}
}

// Get 在命中 TTL 且满足会话 minRevision 要求时返回缓存条目。
func (c *CoreCache) Get(key string, minRevision uint64) (cachedCore, bool) {
	if c == nil {
		return cachedCore{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return cachedCore{}, false
	}
	entry := el.Value.(cachedCore)
	if c.clock().Sub(entry.loadedAt) > c.ttl || (minRevision > 0 && entry.revision < minRevision) {
		c.lru.Remove(el)
		delete(c.items, key)
		return cachedCore{}, false
	}
	c.lru.MoveToFront(el)
	return entry, true
}

// Put 写入或刷新 L0 缓存条目并淘汰最久未用项。
func (c *CoreCache) Put(entry cachedCore) {
	if c == nil || entry.key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.loadedAt = c.clock()
	if el, ok := c.items[entry.key]; ok {
		el.Value = entry
		c.lru.MoveToFront(el)
		return
	}
	if c.lru.Len() >= c.cap {
		if tail := c.lru.Back(); tail != nil {
			old := c.lru.Remove(tail).(cachedCore)
			delete(c.items, old.key)
		}
	}
	c.items[entry.key] = c.lru.PushFront(entry)
}

// Invalidate 立即失效指定作用域键的 L0 缓存。
func (c *CoreCache) Invalidate(key string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.lru.Remove(el)
		delete(c.items, key)
	}
}

// StartPGInvalidationListener 监听 PostgreSQL NOTIFY 频道以在多副本之间即时失效 L0 缓存。
func StartPGInvalidationListener(ctx context.Context, pool *pgxpool.Pool, cache *CoreCache, logger *slog.Logger) {
	if pool == nil || cache == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	go safego.Run("memory.engine.cacheListenInvalidation", func() {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for ctx.Err() == nil {
			if err := listenOnce(ctx, pool, cache); err != nil && ctx.Err() == nil {
				logger.Warn("memory core cache listen/notify disconnected", "error", err)
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(2 * time.Second)
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
	})
}

func listenOnce(ctx context.Context, pool *pgxpool.Pool, cache *CoreCache) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+pgInvalidationChName); err != nil {
		return err
	}
	for {
		note, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if note != nil && note.Payload != "" {
			cache.Invalidate(note.Payload)
		}
	}
}

// LoadRenderedCore 读取 L0 持久化正文并动态拼装活跃 L1 第 3 节目录，支持缓存与 Read-Your-Own-Writes。
func (c *CoreCache) LoadRenderedCore(
	ctx context.Context,
	s store.Store,
	scope store.Scope,
	minRevision uint64,
) (rendered string, rawDoc *store.Document, virtualIndexes map[string]string, fromCache bool, err error) {
	key := scopeKey(scope)
	if entry, ok := c.Get(key, minRevision); ok {
		var doc *store.Document
		if entry.docID != "" {
			doc = &store.Document{ID: entry.docID, Scope: scope.Normalize(), Level: store.LevelCore, VirtualPath: "MEMORY.md", BodyMarkdown: entry.rawBody, Revision: entry.revision}
		}
		return entry.rendered, doc, entry.virtualIndexes, true, nil
	}
	var coreDoc *store.Document
	if doc, getErr := s.GetByPath(ctx, scope, "MEMORY.md"); getErr == nil {
		coreDoc = &doc
	} else if !errors.Is(getErr, store.ErrNotFound) {
		return "", nil, nil, false, getErr
	}
	l1Docs, listErr := listAllDocsByLevel(ctx, s, scope, store.LevelTopic, 200)
	if listErr != nil {
		return "", nil, nil, false, listErr
	}
	var sections store.CoreSections
	var rawBody, docID string
	var rev uint64
	if coreDoc != nil {
		rawBody = coreDoc.BodyMarkdown
		docID = coreDoc.ID
		rev = coreDoc.Revision
		sections = store.ParseCoreSections(rawBody)
	}
	rendered, virtualIndexes = store.RenderCoreWithIndex(sections, l1Docs)
	c.Put(cachedCore{
		key:            key,
		rendered:       rendered,
		rawBody:        rawBody,
		docID:          docID,
		revision:       rev,
		virtualIndexes: virtualIndexes,
	})
	return rendered, coreDoc, virtualIndexes, false, nil
}

func listAllDocsByLevel(ctx context.Context, s store.Store, scope store.Scope, level store.Level, capLimit int) ([]store.Document, error) {
	var all []store.Document
	cursor := ""
	for {
		pageSize := store.DefaultListPageSize
		if capLimit > 0 && len(all)+pageSize > capLimit {
			pageSize = capLimit - len(all)
		}
		if pageSize <= 0 {
			return all, nil
		}
		page, err := s.ListPage(ctx, scope, store.ListQuery{
			Cursor: cursor,
			Size:   pageSize,
			Level:  &level,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == "" || (capLimit > 0 && len(all) >= capLimit) {
			return all, nil
		}
		cursor = page.NextCursor
	}
}
