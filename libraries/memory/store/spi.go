package store

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// ListQuery 控制作用域分页与元数据筛选参数。
type ListQuery struct {
	Cursor         string         `json:"cursor,omitempty"`
	Size           int            `json:"size,omitempty"`
	Level          *Level         `json:"level,omitempty"`
	Status         *Status        `json:"status,omitempty"`
	IncludeExpired bool           `json:"includeExpired,omitempty"`
	IncludePending bool           `json:"includePending,omitempty"`
	IncludeHidden  bool           `json:"includeHidden,omitempty"`
	Filters        map[string]any `json:"filters,omitempty"`
}

// TreeQuery 控制虚拟文档树目录列表的过滤条件。
type TreeQuery struct {
	Level          *Level `json:"level,omitempty"`
	Prefix         string `json:"prefix,omitempty"`
	IncludePending bool   `json:"includePending,omitempty"`
}

// SearchQuery 描述单作用域词法检索条件。
type SearchQuery struct {
	Scope          Scope          `json:"scope"`
	Query          string         `json:"query"`
	TopK           int            `json:"topK"`
	Levels         []Level        `json:"levels,omitempty"`
	Types          []MemoryType   `json:"types,omitempty"`
	MetadataFilter map[string]any `json:"metadataFilter,omitempty"`
	IncludeExpired bool           `json:"includeExpired,omitempty"`
}

// MultiScopeQuery 描述沿 Base Share 继承链的多作用域检索条件。
type MultiScopeQuery struct {
	Mounts         []MountPoint     `json:"mounts"`
	Query          string           `json:"query"`
	TopK           int              `json:"topK"`
	Levels         []Level          `json:"levels,omitempty"`
	Types          []MemoryType     `json:"types,omitempty"`
	MetadataFilter map[string]any   `json:"metadataFilter,omitempty"`
	MinSeqByScope  map[string]int64 `json:"-"` // 仅供 groupchat 等作用域限制成员可见序列起点
}

// SearchHit 表示单条命中的记忆文档及其可解释排序信息。
type SearchHit struct {
	Document    Document `json:"document"`
	Score       float64  `json:"score"`
	LexicalRank int      `json:"lexicalRank,omitempty"`
	ScopeLevel  int      `json:"scopeLevel"`
	Channel     string   `json:"channel,omitempty"`
}

// UpsertCommand 描述带乐观锁 CAS 校验的显式文档写入命令。
type UpsertCommand struct {
	Scope            Scope
	Document         Document
	ExpectedRevision uint64
	Actor            Actor
	Event            string
	Reason           string
}

// DeleteCommand 描述带乐观锁 CAS 校验的删除命令。
type DeleteCommand struct {
	Scope            Scope
	ID               string
	ExpectedRevision uint64
	Actor            Actor
}

// BatchCommit 描述慢通道沉淀或复合交付的原子批量提交操作。
type BatchCommit struct {
	Scope         Scope
	Upserts       []UpsertCommand
	Deletes       []DeleteCommand
	Supersedes    []SupersedeLink
	MarkCompacted []CompactedLink
	Delivery      *DeliveryReceipt
	Actor         Actor
	Reason        string
}

// SupersedeLink 描述旧文档被新文档替代的演化链接。
type SupersedeLink struct {
	OldDocID         string
	ExpectedRevision uint64
	NewDocID         string
}

// CompactedLink 描述 L2 观察文档被沉淀消费进指定 L1 文档的指针。
type CompactedLink struct {
	EpisodeDocID string
	TargetDocID  string
}

// BatchResult 返回原子批量提交生效后的文档清单。
type BatchResult struct {
	Documents []Document `json:"documents"`
}

// Store 是所有可插拔记忆存储驱动必须实现的最小核心契约。
type Store interface {
	Name() string
	Health(ctx context.Context) error
	Close() error

	GetByID(ctx context.Context, scope Scope, id string) (Document, error)
	GetByPath(ctx context.Context, scope Scope, virtualPath string) (Document, error)
	GetByAgent(ctx context.Context, owner, agent, kind, id string) (Document, error)
	ListTree(ctx context.Context, scope Scope, q TreeQuery) ([]TreeNode, error)
	ListPage(ctx context.Context, scope Scope, q ListQuery) (ResultPage[Document], error)
	ListAgentPage(ctx context.Context, owner, agent, kind string, q ListQuery) (ResultPage[Document], error)
	HistoryPage(ctx context.Context, scope Scope, id, cursor string, size int) (ResultPage[VersionEntry], error)

	Search(ctx context.Context, q SearchQuery) ([]SearchHit, error)

	Upsert(ctx context.Context, cmd UpsertCommand) (Document, error)
	Delete(ctx context.Context, scope Scope, id string, expectedRevision uint64, actor Actor) error
	PurgeScope(ctx context.Context, scope Scope, actor Actor) error

	GetDelivery(ctx context.Context, key string) (*DeliveryReceipt, error)
	RecordDelivery(ctx context.Context, receipt DeliveryReceipt) error

	SaveRecentMessages(ctx context.Context, sessionScope string, msgs []RecentMessage, maxKeep int) error
	ListRecentMessages(ctx context.Context, sessionScope string, limit int) ([]RecentMessage, error)
}

// LexicalSearcher 是支持高效原生词法加权检索的可选能力接口。
type LexicalSearcher interface {
	LexicalSearch(ctx context.Context, q MultiScopeQuery) ([]SearchHit, error)
}

// MultiScopeSearcher 是支持单次查询跨越继承链多作用域联合检索的可选能力接口。
type MultiScopeSearcher interface {
	SearchMultiScope(ctx context.Context, q MultiScopeQuery) ([]SearchHit, error)
}

// TransactionalStore 是支持单事务原子提交多篇文档、替代链与交付回执的可选能力接口。
type TransactionalStore interface {
	CommitBatch(ctx context.Context, batch BatchCommit) (BatchResult, error)
}

// TreeProjector 是支持导出只读快照供 Task Sandbox 预冻结挂载的可选能力接口。
type TreeProjector interface {
	ExportScopeSnapshot(ctx context.Context, chain ReadChain) ([]SnapshotFile, error)
}

// SemanticSearcher 为未来超大规模共享库预留的可选向量检索扩展接口，路线 A 默认不启用。
type SemanticSearcher interface {
	SemanticSearch(ctx context.Context, q MultiScopeQuery, vector []float32) ([]SearchHit, error)
}

// AccessTracker 是支持异步记录召回时间戳与长期零召回自动归档的可选能力接口。
type AccessTracker interface {
	TouchRecalled(ctx context.Context, docIDs []string, at time.Time) error
	ArchiveStaleDocs(ctx context.Context, before time.Time, limit int) (int, error)
}

// DriverFactory 定义通过名称与配置构建 Store 驱动实例的工厂函数。
type DriverFactory func(ctx context.Context, cfg map[string]any) (Store, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]DriverFactory{}
)

// Register 将命名存储驱动注册到全局可插拔驱动表。
func Register(name string, factory DriverFactory) {
	if name == "" || factory == nil {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[name] = factory
}

// Open 按驱动名称打开已注册的记忆存储实例。
func Open(ctx context.Context, name string, cfg map[string]any) (Store, error) {
	registryMu.RLock()
	factory, ok := registry[name]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: unknown driver %q", ErrUnavailable, name)
	}
	return factory(ctx, cfg)
}

// RegisteredDrivers 返回已注册存储驱动的有序名称列表。
func RegisteredDrivers() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
