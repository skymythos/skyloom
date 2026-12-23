package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

const (
	defaultRecallTopK         = 5
	defaultContextBudgetBytes = 6144
	defaultSnippetMaxBytes    = 900
	contextualizeTimeout      = 300 * time.Millisecond
)

// ChatCompleter 抽象进程内平台模型调用能力，便于测试与引擎解耦。
type ChatCompleter interface {
	Complete(ctx context.Context, req chatbridge.CompletionRequest) (chatbridge.CompletionResult, error)
}

// RecallRequest 描述一次单轮记忆召回与上下文打包参数。
type RecallRequest struct {
	ScopeInput         ScopeInput
	Chain              *store.ReadChain
	Query              string
	RecentMessages     []store.RecentMessage
	TopK               int
	ContextBudgetBytes int
	MinSessionRevision uint64
	SingleStepNoTools  bool
	Types              []store.MemoryType
	Levels             []store.Level
}

// RecallResult 返回组装完成的隔离上下文、命中的记忆条目与虚拟目录索引。
type RecallResult struct {
	RenderedCore   string
	CoreRevision   uint64
	VirtualIndexes map[string]string
	Hits           []store.SearchHit
	PackedContext  string
	EffectiveQuery string
	NoRecallReason string
}

var chitchatPhrases = map[string]struct{}{
	"hi": {}, "hello": {}, "hey": {}, "ok": {}, "okay": {}, "thanks": {}, "thank you": {},
	"你好": {}, "您好": {}, "收到": {}, "好的": {}, "谢谢": {}, "明白": {}, "嗯": {}, "哈喽": {},
}

var coreferenceMarkers = []string{
	"它", "他", "她", "那个", "这个", "上面", "刚才", "前面", "之前", "那个配置",
	" it ", " that ", " this ", " same ", " above ", " earlier ",
}

// Recall 执行 L0 缓存读取、指代改写、多挂载点词法召回与 Prompt Cache 友好隔离打包。
func (e *Engine) Recall(ctx context.Context, req RecallRequest) (RecallResult, error) {
	started := time.Now()
	if e == nil || e.store == nil {
		return RecallResult{}, store.ErrUnavailable
	}
	chain := resolveRequestChain(req)
	renderedCore, coreDoc, virtualIndexes, fromCache, err := e.cache.LoadRenderedCore(ctx, e.store, chain.Writable, req.MinSessionRevision)
	if err != nil {
		return RecallResult{}, err
	}
	if fromCache {
		e.metrics.observeCacheHit(ctx, chain.Writable.Kind)
	}
	var coreRev uint64
	if coreDoc != nil {
		coreRev = coreDoc.Revision
	}
	out := RecallResult{
		RenderedCore:   renderedCore,
		CoreRevision:   coreRev,
		VirtualIndexes: virtualIndexes,
	}
	if reason := noRecallReason(req.Query); reason != "" {
		out.NoRecallReason = reason
		out.PackedContext = PackMemoryContext(renderedCore, nil, req.ContextBudgetBytes)
		e.metrics.observeRecall(ctx, chain.Writable.Kind, time.Since(started), 0)
		return out, nil
	}

	effectiveQuery := ContextualizeQuery(ctx, req.Query, req.RecentMessages, e.completer)
	out.EffectiveQuery = effectiveQuery
	hits, err := e.searchWithFallback(ctx, chain, req, effectiveQuery)
	if err != nil {
		return RecallResult{}, err
	}
	out.Hits = hits
	out.PackedContext = PackMemoryContext(renderedCore, hits, req.ContextBudgetBytes)
	e.touchRecalledAsync(ctx, hits)
	e.metrics.observeRecall(ctx, chain.Writable.Kind, time.Since(started), len(hits))
	return out, nil
}

func (e *Engine) searchWithFallback(ctx context.Context, chain store.ReadChain, req RecallRequest, effectiveQuery string) ([]store.SearchHit, error) {
	hits, err := e.searchMounts(ctx, chain, req, effectiveQuery)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 && req.SingleStepNoTools {
		hits = e.routeIndexForSingleStep(ctx, chain.Writable, effectiveQuery)
	}
	topK := req.TopK
	if topK <= 0 {
		topK = defaultRecallTopK
	}
	if len(hits) > topK {
		return hits[:topK], nil
	}
	return hits, nil
}

func resolveRequestChain(req RecallRequest) store.ReadChain {
	if req.Chain != nil {
		return *req.Chain
	}
	return ResolveReadChain(req.ScopeInput)
}

func noRecallReason(query string) string {
	trimmed := strings.ToLower(strings.TrimSpace(query))
	if trimmed == "" {
		return "empty_query"
	}
	if _, ok := chitchatPhrases[trimmed]; ok {
		return "chitchat"
	}
	_, terms := store.TokenizeQuery(trimmed)
	_, singleHan := store.SingleHanQuery(trimmed)
	if len(terms) == 0 && !singleHan {
		return "no_lexical_terms"
	}
	return ""
}

// ContextualizeQuery 规则优先重写含指代的查询；仅在含指代词且存在近期上下文时限时 300ms 调用小模型。
func ContextualizeQuery(ctx context.Context, query string, recent []store.RecentMessage, completer ChatCompleter) string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" || len(recent) == 0 || !needsCoreferenceRewrite(trimmed) {
		return trimmed
	}
	if completer != nil {
		callCtx, cancel := context.WithTimeout(ctx, contextualizeTimeout)
		defer cancel()
		rewritten, err := rewriteQueryWithLLM(callCtx, trimmed, recent, completer)
		if err == nil && rewritten != "" {
			return rewritten
		}
	}
	return concatRecentFallback(trimmed, recent)
}

func needsCoreferenceRewrite(query string) bool {
	lower := " " + strings.ToLower(query) + " "
	for _, m := range coreferenceMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

func rewriteQueryWithLLM(ctx context.Context, query string, recent []store.RecentMessage, completer ChatCompleter) (string, error) {
	var ctxBuf strings.Builder
	start := max(0, len(recent)-4)
	for _, m := range recent[start:] {
		ctxBuf.WriteString(m.Role)
		ctxBuf.WriteString(": ")
		ctxBuf.WriteString(strings.TrimSpace(m.Content))
		ctxBuf.WriteByte('\n')
	}
	maxTok := 64
	temp := 0.0
	res, err := completer.Complete(ctx, chatbridge.CompletionRequest{
		Temperature: &temp,
		MaxTokens:   &maxTok,
		Timeout:     contextualizeTimeout,
		Messages: []chatbridge.ChatMessage{
			{Role: "system", Content: "将用户当前含指代的提问改写为独立简洁的检索关键词短语（不超过20词，保留代码标识符/路径），只输出改写结果。"},
			{Role: "user", Content: ctxBuf.String() + "当前问题: " + query},
		},
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Content), nil
}

func concatRecentFallback(query string, recent []store.RecentMessage) string {
	for _, msg := range slices.Backward(recent) {
		prev := strings.TrimSpace(msg.Content)
		if msg.Role != "user" || prev == "" {
			continue
		}
		if len(prev) > 120 {
			prev = prev[:120]
		}
		return prev + " " + query
	}
	return query
}

func (e *Engine) searchMounts(ctx context.Context, chain store.ReadChain, req RecallRequest, effectiveQuery string) ([]store.SearchHit, error) {
	levels := req.Levels
	if len(levels) == 0 {
		levels = []store.Level{store.LevelTopic, store.LevelEpisode}
	}
	mq := store.MultiScopeQuery{
		Mounts:        chain.Mounts,
		Query:         effectiveQuery,
		TopK:          max(defaultRecallTopK, req.TopK),
		Levels:        levels,
		Types:         req.Types,
		MinSeqByScope: req.ScopeInput.SourceSeqMinByScope,
	}
	if searcher, ok := e.store.(store.MultiScopeSearcher); ok {
		return searcher.SearchMultiScope(ctx, mq)
	}
	if lex, ok := e.store.(store.LexicalSearcher); ok {
		return lex.LexicalSearch(ctx, mq)
	}
	return e.searchMountsSequential(ctx, chain.Mounts, mq)
}

func (e *Engine) searchMountsSequential(ctx context.Context, mounts []store.MountPoint, mq store.MultiScopeQuery) ([]store.SearchHit, error) {
	var all []store.SearchHit
	for _, m := range mounts {
		hits, err := e.store.Search(ctx, store.SearchQuery{
			Scope:          m.Scope,
			Query:          mq.Query,
			TopK:           mq.TopK,
			Levels:         mq.Levels,
			Types:          mq.Types,
			MetadataFilter: mq.MetadataFilter,
		})
		if err != nil {
			return nil, err
		}
		for i := range hits {
			hits[i].ScopeLevel = m.ScopeLevel
		}
		all = append(all, hits...)
	}
	return all, nil
}

func (e *Engine) routeIndexForSingleStep(ctx context.Context, scope store.Scope, query string) []store.SearchHit {
	if e.completer == nil {
		return nil
	}
	catalog, ok := e.buildTopicCatalog(ctx, scope)
	if !ok {
		return nil
	}
	paths := e.selectPathsWithCompleter(ctx, catalog, query)
	return e.loadSelectedHits(ctx, scope, paths)
}

func (e *Engine) buildTopicCatalog(ctx context.Context, scope store.Scope) (string, bool) {
	lv := store.LevelTopic
	nodes, err := e.store.ListTree(ctx, scope, store.TreeQuery{Level: &lv})
	if err != nil || len(nodes) == 0 {
		return "", false
	}
	var catalog strings.Builder
	for _, n := range nodes[:min(len(nodes), 40)] {
		fmt.Fprintf(&catalog, "- %s: %s (%s)\n", n.VirtualPath, n.Title, n.Summary)
	}
	return catalog.String(), true
}

func (e *Engine) selectPathsWithCompleter(ctx context.Context, catalog, query string) []string {
	maxTok := 96
	temp := 0.0
	res, err := e.completer.Complete(ctx, chatbridge.CompletionRequest{
		Temperature:    &temp,
		MaxTokens:      &maxTok,
		Timeout:        contextualizeTimeout,
		ResponseFormat: map[string]any{"type": "json_object"},
		Messages: []chatbridge.ChatMessage{
			{Role: "system", Content: `从给定目录中选出最多2个最相关的虚拟路径，输出 JSON {"paths":["..."]}，无相关则输出 {"paths":[]}。`},
			{Role: "user", Content: "目录:\n" + catalog + "\n问题: " + query},
		},
	})
	if err != nil {
		return nil
	}
	var parsed struct {
		Paths []string `json:"paths"`
	}
	if json.Unmarshal([]byte(res.Content), &parsed) != nil {
		return nil
	}
	return parsed.Paths[:min(2, len(parsed.Paths))]
}

func (e *Engine) loadSelectedHits(ctx context.Context, scope store.Scope, paths []string) []store.SearchHit {
	var hits []store.SearchHit
	for _, p := range paths {
		doc, err := e.store.GetByPath(ctx, scope, p)
		if err == nil && doc.Enabled {
			hits = append(hits, store.SearchHit{Document: doc, Score: 0.6, ScopeLevel: 0, Channel: "index_router"})
		}
	}
	return hits
}

func (e *Engine) touchRecalledAsync(ctx context.Context, hits []store.SearchHit) {
	tracker, ok := e.store.(store.AccessTracker)
	if !ok || len(hits) == 0 {
		return
	}
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		if h.Document.ID != "" {
			ids = append(ids, h.Document.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	baseCtx := context.WithoutCancel(ctx)
	go func() {
		touchCtx, cancel := context.WithTimeout(baseCtx, 2*time.Second)
		defer cancel()
		_ = tracker.TouchRecalled(touchCtx, ids, time.Now().UTC())
	}()
}

// PackMemoryContext 使用隔离围栏打包 L0 常驻层与按需召回片段，保证预算边界与防注入逃逸。
func PackMemoryContext(renderedCore string, hits []store.SearchHit, budgetBytes int) string {
	if budgetBytes <= 0 {
		budgetBytes = defaultContextBudgetBytes
	}
	var b strings.Builder
	b.WriteString(`<memory_context trust="reference_only">` + "\n")
	if strings.TrimSpace(renderedCore) != "" {
		b.WriteString(EscapePromptContextFencing(strings.TrimSpace(renderedCore)))
		b.WriteString("\n")
	}
	if len(hits) > 0 {
		b.WriteString("\n### Recalled Memory\n")
		ordered := slices.Clone(hits)
		for _, h := range ordered {
			snippet := store.ExtractMatchedSection(h.Document.BodyMarkdown, "", defaultSnippetMaxBytes)
			entry := fmt.Sprintf("- [%s | %s] %s\n",
				h.Document.VirtualPath,
				h.Document.UpdatedAt.UTC().Format("2006-01-02"),
				EscapePromptContextFencing(strings.TrimSpace(snippet)),
			)
			if b.Len()+len(entry)+32 > budgetBytes {
				break
			}
			b.WriteString(entry)
		}
	}
	b.WriteString("</memory_context>")
	return b.String()
}
