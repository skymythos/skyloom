package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultCompactionConcurrency = 4
	defaultDebounceInterval      = 30 * time.Second
)

// EngineConfig 定义原生记忆引擎的依赖与运行阈值。
type EngineConfig struct {
	Store                 store.Store
	Completer             ChatCompleter
	PGPool                *pgxpool.Pool
	Cache                 *CoreCache
	MaxConcurrentCompacts int
	DebounceInterval      time.Duration
	Clock                 func() time.Time
}

// Engine 统一协调 Fast Path L2 写入、Slow Path 无连接沉淀合并、Recall 与生命周期归档。
type Engine struct {
	store     store.Store
	completer ChatCompleter
	pool      *pgxpool.Pool
	cache     *CoreCache
	metrics   *metrics
	sem       chan struct{}
	debounce  time.Duration
	clock     func() time.Time
	scopeMu   sync.Map // map[string]*sync.Mutex
	lastRun   sync.Map // map[string]time.Time
}

// NewEngine 构造原生记忆引擎实例。
func NewEngine(cfg EngineConfig) (*Engine, error) {
	if cfg.Store == nil {
		return nil, store.ErrInvalid
	}
	conc := cfg.MaxConcurrentCompacts
	if conc <= 0 {
		conc = defaultCompactionConcurrency
	}
	debounce := cfg.DebounceInterval
	if debounce <= 0 {
		debounce = defaultDebounceInterval
	}
	clock := cfg.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	cache := cfg.Cache
	if cache == nil {
		cache = NewCoreCache(defaultCoreCacheTTL, defaultCoreCacheCap, clock)
	}
	return &Engine{
		store:     cfg.Store,
		completer: cfg.Completer,
		pool:      cfg.PGPool,
		cache:     cache,
		metrics:   newMetrics(),
		sem:       make(chan struct{}, conc),
		debounce:  debounce,
		clock:     clock,
	}, nil
}

// FastWriteEpisode 执行 Fast Path：校验安全护栏并原子落盘 L2 原始情节日志与可选交付回执。
type FastWriteRequest struct {
	Scope          store.Scope
	SessionScope   string
	Content        string
	Title          string
	TrustTier      store.TrustTier
	SourceRef      map[string]any
	Metadata       map[string]any
	RecentMessages []store.RecentMessage
	MaxRecentKeep  int
	Delivery       *store.DeliveryReceipt
	Actor          store.Actor
}

// FastWriteEpisode 执行 L2 情节快速落盘，不触发同步 LLM 合并，保证请求低延迟。
func (e *Engine) FastWriteEpisode(ctx context.Context, req FastWriteRequest) (store.Document, error) {
	if e == nil || e.store == nil || !req.Scope.Valid() {
		return store.Document{}, store.ErrInvalid
	}
	if replayed, handled, err := e.checkFastWriteDelivery(ctx, req); err != nil || handled {
		return replayed, err
	}
	clean, ok, reason := SanitizeAndClassify(req.Content, store.LevelEpisode, store.TypeFact, req.TrustTier)
	if !ok {
		e.metrics.observeGuardBlock(ctx, reason)
		return store.Document{}, fmt.Errorf("%w: %s", store.ErrForbidden, reason)
	}
	cmd := buildFastWriteCmd(req, clean, e.clock())
	saved, err := e.commitFastWrite(ctx, cmd, req.Delivery)
	if err != nil {
		return store.Document{}, err
	}
	e.saveRecentForFastWrite(ctx, req)
	return saved, nil
}

func (e *Engine) checkFastWriteDelivery(ctx context.Context, req FastWriteRequest) (store.Document, bool, error) {
	if req.Delivery == nil || req.Delivery.DeliveryKey == "" {
		return store.Document{}, false, nil
	}
	existing, err := e.store.GetDelivery(ctx, req.Delivery.DeliveryKey)
	if err != nil || existing == nil {
		return store.Document{}, false, err
	}
	if existing.Fingerprint != req.Delivery.Fingerprint {
		return store.Document{}, true, store.ErrConflict
	}
	if len(existing.DocIDs) > 0 {
		if doc, err := e.store.GetByID(ctx, req.Scope, existing.DocIDs[0]); err == nil {
			return doc, true, nil
		}
	}
	return store.Document{}, true, nil
}

func buildFastWriteCmd(req FastWriteRequest, clean string, now time.Time) store.UpsertCommand {
	docID := uuid.NewString()
	return store.UpsertCommand{
		Scope: req.Scope,
		Actor: req.Actor,
		Event: "FAST_WRITE_L2",
		Document: store.Document{
			ID:           docID,
			Level:        store.LevelEpisode,
			VirtualPath:  fmt.Sprintf("episodes/%s/%s.md", now.Format("2006-01-02"), docID),
			Title:        strings.TrimSpace(req.Title),
			Type:         store.TypeFact,
			Status:       store.StatusActive,
			TrustTier:    req.TrustTier,
			Enabled:      true,
			BodyMarkdown: clean,
			Metadata:     req.Metadata,
			SourceRef:    req.SourceRef,
		},
	}
}

func (e *Engine) saveRecentForFastWrite(ctx context.Context, req FastWriteRequest) {
	if req.SessionScope == "" || len(req.RecentMessages) == 0 {
		return
	}
	maxKeep := req.MaxRecentKeep
	if maxKeep <= 0 {
		maxKeep = 20
	}
	_ = e.store.SaveRecentMessages(ctx, req.SessionScope, req.RecentMessages, maxKeep)
}

func (e *Engine) commitFastWrite(ctx context.Context, cmd store.UpsertCommand, delivery *store.DeliveryReceipt) (store.Document, error) {
	if txStore, ok := e.store.(store.TransactionalStore); ok && delivery != nil {
		rec := *delivery
		rec.DocIDs = []string{cmd.Document.ID}
		res, err := txStore.CommitBatch(ctx, store.BatchCommit{
			Scope:    cmd.Scope,
			Upserts:  []store.UpsertCommand{cmd},
			Delivery: &rec,
			Actor:    cmd.Actor,
			Reason:   "fast_write_episode",
		})
		if err != nil || len(res.Documents) == 0 {
			return store.Document{}, err
		}
		return res.Documents[0], nil
	}
	saved, err := e.store.Upsert(ctx, cmd)
	if err != nil {
		return store.Document{}, err
	}
	if delivery != nil && delivery.DeliveryKey != "" {
		rec := *delivery
		rec.DocIDs = []string{saved.ID}
		if err := e.store.RecordDelivery(ctx, rec); err != nil {
			return store.Document{}, err
		}
	}
	return saved, nil
}

// CompactRequest 描述异步慢通道巩固沉淀与 L1/L0 整合的触发参数。
type CompactRequest struct {
	Scope       store.Scope
	Force       bool
	MaxEpisodes int
	Actor       store.Actor
}

// CompactResult 返回本次巩固处理的 L2 条数、产出 L1 文档以及是否因锁或防抖跳过。
type CompactResult struct {
	Skipped          bool
	SkipReason       string
	ConsumedEpisodes int
	WrittenDocuments []store.Document
	SupersededDocIDs []string
}

type compactionDecision struct {
	ConsensusAppend string         `json:"consensusAppend"`
	Operations      []compactionOp `json:"operations"`
}

// CompactScope 执行三段式无锁连接巩固（短读全量 L1 + L2 -> 无连接调 LLM -> 短事务 CommitBatch CAS 落盘）。
func (e *Engine) CompactScope(ctx context.Context, req CompactRequest) (CompactResult, error) {
	if e == nil || e.store == nil || !req.Scope.Valid() {
		return CompactResult{}, store.ErrInvalid
	}
	key := scopeKey(req.Scope)
	if !req.Force && e.isDebounced(key) {
		e.metrics.observeCompaction(ctx, req.Scope.Kind, "debounced")
		return CompactResult{Skipped: true, SkipReason: "debounced"}, nil
	}
	if err := e.acquireSem(ctx); err != nil {
		return CompactResult{}, err
	}
	defer func() { <-e.sem }()
	return e.compactLocked(ctx, key, req)
}

func (e *Engine) compactLocked(ctx context.Context, key string, req CompactRequest) (CompactResult, error) {
	mu := e.lockForScope(key)
	mu.Lock()
	defer mu.Unlock()
	unlockPG, acquired := e.tryPGAdvisoryLock(ctx, key)
	if !acquired {
		e.metrics.observeCompaction(ctx, req.Scope.Kind, "lock_contended")
		return CompactResult{Skipped: true, SkipReason: "lock_contended"}, nil
	}
	defer unlockPG()

	// Stage 1: 短事务/短查询读取全量扁平 L1 与待沉淀 L2，立刻释放连接
	l0Doc, l1Docs, episodes, err := e.loadCompactionInputs(ctx, req.Scope, req.MaxEpisodes)
	if err != nil {
		return CompactResult{}, err
	}
	if len(episodes) == 0 {
		return CompactResult{Skipped: true, SkipReason: "no_episodes"}, nil
	}
	// Stage 2: 无数据库连接执行 LLM 决策（无 completer 时降级规则跳过）
	if e.completer == nil {
		return CompactResult{Skipped: true, SkipReason: "no_completer"}, nil
	}
	return e.finishCompaction(ctx, key, req, l0Doc, l1Docs, episodes)
}

func (e *Engine) finishCompaction(
	ctx context.Context,
	key string,
	req CompactRequest,
	l0Doc *store.Document,
	l1Docs, episodes []store.Document,
) (CompactResult, error) {
	decision, err := e.decideCompaction(ctx, l1Docs, episodes)
	if err != nil {
		e.metrics.observeCompaction(ctx, req.Scope.Kind, "llm_failed")
		return CompactResult{}, err
	}
	// Stage 3: 构建并原子提交 BatchCommit（校验 L0 铁律保护、Evidence Grounding 与 candidate 审批门禁）
	batch, err := e.buildCompactionBatch(req, l0Doc, l1Docs, episodes, decision)
	if err != nil {
		return CompactResult{}, err
	}
	res, err := e.commitCompactionBatch(ctx, batch)
	if err != nil {
		e.metrics.observeCompaction(ctx, req.Scope.Kind, "commit_failed")
		return CompactResult{}, err
	}
	e.lastRun.Store(key, e.clock())
	e.cache.Invalidate(key)
	e.metrics.observeCompaction(ctx, req.Scope.Kind, "committed")
	return CompactResult{
		ConsumedEpisodes: len(episodes),
		WrittenDocuments: res.Documents,
	}, nil
}

func (e *Engine) loadCompactionInputs(ctx context.Context, scope store.Scope, maxEpisodes int) (*store.Document, []store.Document, []store.Document, error) {
	var coreDoc *store.Document
	if doc, err := e.store.GetByPath(ctx, scope, "MEMORY.md"); err == nil {
		coreDoc = &doc
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, nil, nil, err
	}
	l1Docs, err := listAllDocsByLevel(ctx, e.store, scope, store.LevelTopic, 0)
	if err != nil {
		return nil, nil, nil, err
	}
	if maxEpisodes <= 0 {
		maxEpisodes = 20
	}
	episodes, err := listAllDocsByLevel(ctx, e.store, scope, store.LevelEpisode, maxEpisodes)
	if err != nil {
		return nil, nil, nil, err
	}
	return coreDoc, l1Docs, episodes, nil
}

func (e *Engine) decideCompaction(ctx context.Context, l1Docs, episodes []store.Document) (compactionDecision, error) {
	var prompt strings.Builder
	prompt.WriteString("现有 L1 文档清单:\n")
	for _, d := range l1Docs {
		fmt.Fprintf(&prompt, "- id=%s path=%s title=%q summary=%q\n", d.ID, d.VirtualPath, d.Title, d.Summary)
	}
	prompt.WriteString("\n待整合 L2 观察日志:\n")
	for _, ep := range episodes {
		fmt.Fprintf(&prompt, "- id=%s body=%s\n", ep.ID, ep.BodyMarkdown)
	}
	temp := 0.0
	maxTok := 1200
	res, err := e.completer.Complete(ctx, chatbridge.CompletionRequest{
		Temperature:    &temp,
		MaxTokens:      &maxTok,
		ResponseFormat: map[string]any{"type": "json_object"},
		Messages: []chatbridge.ChatMessage{
			{Role: "system", Content: `你是记忆巩固整理器。根据待整合 L2 日志更新/新增或替代 L1 文档。输出 JSON {"consensusAppend":"","operations":[{"action":"add|update|supersede|noop","targetId":"","virtualPath":"topics/xxx.md","title":"","summary":"","type":"fact|method|instruction","bodyMarkdown":"","evidenceQuote":""}]}。严禁编造未经原文证实的细节，必须从 L2 日志摘录 evidenceQuote。`},
			{Role: "user", Content: prompt.String()},
		},
	})
	if err != nil {
		return compactionDecision{}, err
	}
	var dec compactionDecision
	if err := json.Unmarshal([]byte(res.Content), &dec); err != nil {
		return compactionDecision{}, err
	}
	return dec, nil
}

func (e *Engine) buildCompactionBatch(
	req CompactRequest,
	coreDoc *store.Document,
	l1Docs, episodes []store.Document,
	dec compactionDecision,
) (store.BatchCommit, error) {
	l1ByID := make(map[string]store.Document, len(l1Docs))
	for _, d := range l1Docs {
		l1ByID[d.ID] = d
	}
	combinedText := combineEpisodeText(episodes)
	batch := store.BatchCommit{Scope: req.Scope, Actor: req.Actor, Reason: "slow_compaction"}
	revState := store.ReviewNone
	if RequiresHumanApproval(req.Scope.Kind) {
		revState = store.ReviewCandidate
	}
	var primaryTargetID string
	for _, op := range dec.Operations {
		cmd, supersedes, docID, ok := buildCompactionOp(req, l1ByID, combinedText, revState, op)
		if !ok {
			continue
		}
		if primaryTargetID == "" {
			primaryTargetID = docID
		}
		batch.Upserts = append(batch.Upserts, cmd)
		batch.Supersedes = append(batch.Supersedes, supersedes...)
	}
	if coreCmd, ok := buildCoreConsensusUpsert(req, coreDoc, dec.ConsensusAppend, revState); ok {
		batch.Upserts = append(batch.Upserts, coreCmd)
	}
	for _, ep := range episodes {
		batch.MarkCompacted = append(batch.MarkCompacted, store.CompactedLink{
			EpisodeDocID: ep.ID,
			TargetDocID:  primaryTargetID,
		})
	}
	return batch, nil
}

func combineEpisodeText(episodes []store.Document) string {
	var epBuf strings.Builder
	for _, ep := range episodes {
		epBuf.WriteString(ep.BodyMarkdown)
		epBuf.WriteByte('\n')
	}
	return epBuf.String()
}

type compactionOp struct {
	Action        string `json:"action"`
	TargetID      string `json:"targetId"`
	VirtualPath   string `json:"virtualPath"`
	Title         string `json:"title"`
	Summary       string `json:"summary"`
	Type          string `json:"type"`
	BodyMarkdown  string `json:"bodyMarkdown"`
	EvidenceQuote string `json:"evidenceQuote"`
}

func buildCompactionOp(
	req CompactRequest,
	l1ByID map[string]store.Document,
	combinedText string,
	revState store.ReviewState,
	op compactionOp,
) (store.UpsertCommand, []store.SupersedeLink, string, bool) {
	if op.Action == "noop" || op.Action == "" || !VerifyEvidenceGrounding(op.EvidenceQuote, combinedText) {
		return store.UpsertCommand{}, nil, "", false
	}
	memType := store.MemoryType(op.Type)
	if memType == "" {
		memType = store.TypeFact
	}
	cleanBody, ok, _ := SanitizeAndClassify(op.BodyMarkdown, store.LevelTopic, memType, store.TrustTaskEvidence)
	if !ok {
		return store.UpsertCommand{}, nil, "", false
	}
	newID, expectedRev, supersedes := resolveOpTarget(op, l1ByID)
	vpath := strings.TrimSpace(op.VirtualPath)
	if vpath == "" {
		vpath = "topics/" + newID + ".md"
	}
	return store.UpsertCommand{
		Scope:            req.Scope,
		ExpectedRevision: expectedRev,
		Actor:            req.Actor,
		Event:            "COMPACT_" + strings.ToUpper(op.Action),
		Document: store.Document{
			ID:           newID,
			Level:        store.LevelTopic,
			VirtualPath:  vpath,
			Title:        strings.TrimSpace(op.Title),
			Summary:      strings.TrimSpace(op.Summary),
			Type:         memType,
			Status:       store.StatusActive,
			ReviewState:  revState,
			TrustTier:    store.TrustTaskEvidence,
			Enabled:      true,
			BodyMarkdown: cleanBody,
		},
	}, supersedes, newID, true
}
