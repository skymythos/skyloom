package storepg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultReadTimeout   = 500 * time.Millisecond
	defaultWriteTimeout  = 5 * time.Second
	defaultNotifyChannel = "fusion_memory_core_invalidation"
)

type queryExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Config 定义 PostgreSQL 原生记忆存储驱动的可选运行参数。
type Config struct {
	Schema         string
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	AccessThrottle time.Duration
	NotifyChannel  string
	Clock          func() time.Time
}

// Store 基于 PostgreSQL fusion_agent_memory Schema 实现完整的分层记忆存储与可选扩展接口。
type Store struct {
	pool          *pgxpool.Pool
	tx            pgx.Tx
	schema        string
	readTimeout   time.Duration
	writeTimeout  time.Duration
	notifyChannel string
	clock         func() time.Time
	throttle      *accessThrottle
}

// New 基于已有数据库连接池构造原生记忆存储驱动实例。
func New(pool *pgxpool.Pool, cfg Config) (*Store, error) {
	if pool == nil {
		return nil, store.ErrInvalid
	}
	cfg = normalizeConfig(cfg)
	if !validSchemaPattern.MatchString(cfg.Schema) {
		return nil, fmt.Errorf("%w: invalid schema %q", store.ErrInvalid, cfg.Schema)
	}
	return &Store{
		pool:          pool,
		schema:        cfg.Schema,
		readTimeout:   cfg.ReadTimeout,
		writeTimeout:  cfg.WriteTimeout,
		notifyChannel: cfg.NotifyChannel,
		clock:         cfg.Clock,
		throttle:      newAccessThrottle(cfg.AccessThrottle),
	}, nil
}

func normalizeConfig(cfg Config) Config {
	if cfg.Schema == "" {
		cfg.Schema = DefaultSchema
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = defaultReadTimeout
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = defaultWriteTimeout
	}
	if cfg.AccessThrottle <= 0 {
		cfg.AccessThrottle = defaultAccessThrottle
	}
	if cfg.NotifyChannel == "" {
		cfg.NotifyChannel = defaultNotifyChannel
	}
	if cfg.Clock == nil {
		cfg.Clock = func() time.Time { return time.Now().UTC() }
	}
	return cfg
}

// WithTx 返回绑定到调用方已有 pgx.Tx 的存储视图，供 groupchat/records 跨 Schema 同事务联动。
func (s *Store) WithTx(tx pgx.Tx) *Store {
	if s == nil {
		return nil
	}
	cp := *s
	cp.tx = tx
	return &cp
}

// Name 返回当前存储驱动标识。
func (s *Store) Name() string { return "postgres" }

// Health 检查 PostgreSQL 记忆存储与核心表连通性。
func (s *Store) Health(ctx context.Context) error {
	if s == nil || (s.pool == nil && s.tx == nil) {
		return store.ErrUnavailable
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	var one int
	if err := s.runner().QueryRow(c, "SELECT 1 FROM "+s.tbl("fusion_memory_docs")+" LIMIT 0").Scan(&one); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return store.ErrUnavailable
		}
	}
	return nil
}

// Close 遵循可插拔驱动契约；外置共享池的生命周期由控制面统一关闭。
func (s *Store) Close() error { return nil }

func (s *Store) tbl(name string) string {
	return s.schema + "." + name
}

func (s *Store) runner() queryExecer {
	if s.tx != nil {
		return s.tx
	}
	return s.pool
}

func (s *Store) readCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.readTimeout <= 0 {
		return ctx, func() {}
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.readTimeout)
}

func (s *Store) writeCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.writeTimeout <= 0 {
		return ctx, func() {}
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.writeTimeout)
}

func (s *Store) runInTx(ctx context.Context, fn func(pgx.Tx) error) error {
	if s.tx != nil {
		return fn(s.tx)
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GetByID 按作用域和主键读取单篇记忆文档。
func (s *Store) GetByID(ctx context.Context, scope store.Scope, id string) (store.Document, error) {
	if !scope.Valid() || strings.TrimSpace(id) == "" {
		return store.Document{}, store.ErrInvalid
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE d.id = $1::uuid AND d.status <> 'deleted'`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"))
	doc, err := scanDocument(s.runner().QueryRow(c, sql, id))
	if err != nil {
		return store.Document{}, err
	}
	if doc.Scope.Normalize() != scope.Normalize() {
		return store.Document{}, store.ErrForbidden
	}
	return doc, nil
}

// GetByPath 按作用域和虚拟路径读取当前主干或唯一匹配记忆文档。
func (s *Store) GetByPath(ctx context.Context, scope store.Scope, virtualPath string) (store.Document, error) {
	if !scope.Valid() || strings.TrimSpace(virtualPath) == "" {
		return store.Document{}, store.ErrInvalid
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	clean := strings.TrimPrefix(strings.TrimSpace(strings.ReplaceAll(virtualPath, "\\", "/")), "/")
	q := queryArgs{}
	appendScopeClauses(&q, "d.", scope)
	q.add("d.virtual_path = $%d", clean)
	q.addRaw("d.status NOT IN ('deleted', 'superseded', 'archived')")
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE %s
		ORDER BY (CASE WHEN d.status = 'active' AND d.review_state IN ('', 'approved') THEN 0 ELSE 1 END) ASC LIMIT 1`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"), q.whereSQL())
	return scanDocument(s.runner().QueryRow(c, sql, q.args...))
}

// GetByAgent 按 owner/agent/kind 与主键读取文档，保留历史直读兼容。
func (s *Store) GetByAgent(ctx context.Context, owner, agent, kind, id string) (store.Document, error) {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(kind) == "" || strings.TrimSpace(id) == "" {
		return store.Document{}, store.ErrInvalid
	}
	if strings.TrimSpace(agent) == "" {
		agent = "root"
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	q := queryArgs{}
	q.add("d.owner = $%d", owner)
	q.add("d.agent = $%d", agent)
	q.add("d.kind = $%d", kind)
	q.add("d.id = $%d::uuid", id)
	q.addRaw("d.status <> 'deleted'")
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE %s`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"), q.whereSQL())
	return scanDocument(s.runner().QueryRow(c, sql, q.args...))
}

// ListTree 列出指定作用域的精简目录树节点。
func (s *Store) ListTree(ctx context.Context, scope store.Scope, tq store.TreeQuery) ([]store.TreeNode, error) {
	if !scope.Valid() {
		return nil, store.ErrInvalid
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	q := queryArgs{}
	appendScopeClauses(&q, "", scope)
	if tq.Level != nil {
		q.add("level = $%d", int16(*tq.Level))
	}
	if prefix := strings.TrimPrefix(strings.TrimSpace(tq.Prefix), "/"); prefix != "" {
		q.add("virtual_path LIKE $%d", prefix+"%")
	}
	if tq.IncludePending {
		q.addRaw("status IN ('active', 'pending')")
	} else {
		q.addRaw("status = 'active'")
	}
	sql := fmt.Sprintf(`SELECT id::text, level, virtual_path, title, summary, type, status, review_state, enabled, pinned, revision, updated_at
		FROM %s WHERE %s ORDER BY level ASC, virtual_path ASC`, s.tbl("fusion_memory_docs"), q.whereSQL())
	rows, err := s.runner().Query(c, sql, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectTreeNodes(rows)
}

func collectTreeNodes(rows pgx.Rows) ([]store.TreeNode, error) {
	nodes := []store.TreeNode{}
	for rows.Next() {
		var n store.TreeNode
		var level int16
		var typ, st, revState string
		var rev int64
		if err := rows.Scan(&n.DocID, &level, &n.VirtualPath, &n.Title, &n.Summary, &typ, &st, &revState, &n.Enabled, &n.Pinned, &rev, &n.UpdatedAt); err != nil {
			return nil, err
		}
		n.Level = clampLevel(level)
		n.Type = store.MemoryType(typ)
		n.Status = store.Status(st)
		n.ReviewState = store.ReviewState(revState)
		n.Revision = uint64(max(0, rev))
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

// ListPage 按 UUID 游标分页读取单个作用域的文档列表。
func (s *Store) ListPage(ctx context.Context, scope store.Scope, lq store.ListQuery) (store.ResultPage[store.Document], error) {
	if !scope.Valid() {
		return store.ResultPage[store.Document]{}, store.ErrInvalid
	}
	q := queryArgs{}
	appendScopeClauses(&q, "d.", scope)
	return s.execListPage(ctx, q, lq)
}

// ListAgentPage 按 owner/agent/kind 分页读取跨 workspace 聚合列表。
func (s *Store) ListAgentPage(ctx context.Context, owner, agent, kind string, lq store.ListQuery) (store.ResultPage[store.Document], error) {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(kind) == "" {
		return store.ResultPage[store.Document]{}, store.ErrInvalid
	}
	if strings.TrimSpace(agent) == "" {
		agent = "root"
	}
	q := queryArgs{}
	q.add("d.owner = $%d", owner)
	q.add("d.agent = $%d", agent)
	q.add("d.kind = $%d", kind)
	return s.execListPage(ctx, q, lq)
}

func (s *Store) execListPage(ctx context.Context, q queryArgs, lq store.ListQuery) (store.ResultPage[store.Document], error) {
	size := lq.Size
	if size <= 0 {
		size = store.DefaultListPageSize
	}
	if size > 100 {
		return store.ResultPage[store.Document]{}, store.ErrInvalid
	}
	if err := appendListFilters(&q, "d.", lq, s.clock()); err != nil {
		return store.ResultPage[store.Document]{}, err
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	sql := fmt.Sprintf(`SELECT %s FROM %s d LEFT JOIN %s a ON a.doc_id = d.id WHERE %s ORDER BY d.id ASC LIMIT %d`,
		docSelectCols, s.tbl("fusion_memory_docs"), s.tbl("fusion_memory_access"), q.whereSQL(), size+1)
	rows, err := s.runner().Query(c, sql, q.args...)
	if err != nil {
		return store.ResultPage[store.Document]{}, err
	}
	defer rows.Close()
	return collectPage(rows, size, scanDocument, func(d store.Document) string { return d.ID })
}

func collectPage[T any](rows pgx.Rows, size int, scan func(pgx.Row) (T, error), idOf func(T) string) (store.ResultPage[T], error) {
	items := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return store.ResultPage[T]{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return store.ResultPage[T]{}, err
	}
	var next string
	if len(items) > size {
		next = idOf(items[size-1])
		items = items[:size]
	}
	return store.ResultPage[T]{Items: items, NextCursor: next}, nil
}

// HistoryPage 按版本号倒序读取指定文档的修改历史。
func (s *Store) HistoryPage(ctx context.Context, scope store.Scope, id, cursor string, size int) (store.ResultPage[store.VersionEntry], error) {
	if _, err := s.GetByID(ctx, scope, id); err != nil {
		return store.ResultPage[store.VersionEntry]{}, err
	}
	if size <= 0 {
		size = store.DefaultListPageSize
	}
	if size > 100 {
		return store.ResultPage[store.VersionEntry]{}, store.ErrInvalid
	}
	q := queryArgs{}
	q.add("doc_id = $%d::uuid", id)
	if cursor != "" {
		cur, err := validateOptionalCursor(cursor)
		if err != nil {
			return store.ResultPage[store.VersionEntry]{}, err
		}
		q.add("id > $%d::uuid", cur)
	}
	c, cancel := s.readCtx(ctx)
	defer cancel()
	sql := fmt.Sprintf(`SELECT id::text, doc_id::text, revision, event, old_markdown, new_markdown, snapshot, actor_id, actor_role, reason, created_at
		FROM %s WHERE %s ORDER BY revision ASC, id ASC LIMIT %d`, s.tbl("fusion_memory_versions"), q.whereSQL(), size+1)
	rows, err := s.runner().Query(c, sql, q.args...)
	if err != nil {
		return store.ResultPage[store.VersionEntry]{}, err
	}
	defer rows.Close()
	return collectPage(rows, size, scanVersion, func(v store.VersionEntry) string { return v.ID })
}
