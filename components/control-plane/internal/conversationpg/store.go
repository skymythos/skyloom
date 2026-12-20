package conversationpg

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// Store 定义控制面 PG + S3 对话权威层的核心读写、并发准入与迁移状态操作。
type Store interface {
	UpsertConversation(ctx context.Context, conv Conversation) error
	GetConversation(ctx context.Context, userID, conversationID string) (Conversation, error)
	ListConversations(ctx context.Context, userID, workspaceID string) ([]Conversation, error)
	ListConversationStatuses(ctx context.Context, userID, workspaceID string) (map[string]ConversationStatusSummary, error)

	UpsertMessage(ctx context.Context, msg Message) error
	ListMessages(ctx context.Context, userID, conversationID string) ([]Message, error)

	AdmitTurn(ctx context.Context, turn Turn) error
	UpsertTurn(ctx context.Context, turn Turn) error
	ListTurns(ctx context.Context, userID, conversationID string) ([]Turn, error)

	AppendEvent(ctx context.Context, ev Event) error
	AppendEventSequenced(ctx context.Context, ev Event) (Event, error)
	ListEvents(ctx context.Context, userID, conversationID string, afterSeq int64) ([]Event, error)

	UpsertAuxiliary(ctx context.Context, rec AuxiliaryRecord) error
	GetAuxiliary(ctx context.Context, userID, tableKind, recordID string) (AuxiliaryRecord, error)
	ListAuxiliaryByParent(ctx context.Context, userID, tableKind, parentID string) ([]AuxiliaryRecord, error)

	UpsertProject(ctx context.Context, p Project) error
	UpsertProjectThread(ctx context.Context, th ProjectThread) error
	ListProjectThreads(ctx context.Context, userID, projectID string) ([]ProjectThread, error)

	UpsertGroupProjection(ctx context.Context, gp GroupProjection) error
	UpsertArchivedMetadata(ctx context.Context, am ArchivedMetadata) error

	GetCutover(ctx context.Context, userID, workspaceID string) (CutoverRecord, bool, error)
	SaveCutover(ctx context.Context, rec CutoverRecord) error
}

// MemoryStore 提供与 PostgresStore 语义等价的线程安全内存实现，用于单元测试与离线演练。
type MemoryStore struct {
	blobs transcriptstore.BlobSink

	mu            sync.RWMutex
	conversations map[string]Conversation
	messages      map[string]Message
	turns         map[string]Turn
	events        map[string]Event
	projects      map[string]Project
	threads       map[string]ProjectThread
	groups        map[string]GroupProjection
	archives      map[string]ArchivedMetadata
	auxiliary     map[string]AuxiliaryRecord
	cutovers      map[string]CutoverRecord
}

// NewMemoryStore 构造带可选 S3 BlobSink 大载荷卸载能力的内存对话存储。
func NewMemoryStore(blobs transcriptstore.BlobSink) *MemoryStore {
	if blobs == nil {
		blobs = transcriptstore.NewMemoryBlobSink()
	}
	return &MemoryStore{
		blobs:         blobs,
		conversations: make(map[string]Conversation),
		messages:      make(map[string]Message),
		turns:         make(map[string]Turn),
		events:        make(map[string]Event),
		projects:      make(map[string]Project),
		threads:       make(map[string]ProjectThread),
		groups:        make(map[string]GroupProjection),
		archives:      make(map[string]ArchivedMetadata),
		auxiliary:     make(map[string]AuxiliaryRecord),
		cutovers:      make(map[string]CutoverRecord),
	}
}

// UpsertConversation 写入或更新一条会话记录。
func (m *MemoryStore) UpsertConversation(_ context.Context, conv Conversation) error {
	if strings.TrimSpace(conv.UserID) == "" || strings.TrimSpace(conv.ID) == "" {
		return ErrInvalid
	}
	if conv.UpdatedAt.IsZero() {
		conv.UpdatedAt = time.Now().UTC()
	}
	m.mu.Lock()
	m.conversations[scopedKey(conv.UserID, conv.ID)] = conv
	m.mu.Unlock()
	return nil
}

// GetConversation 读取指定用户的单条会话记录。
func (m *MemoryStore) GetConversation(_ context.Context, userID, conversationID string) (Conversation, error) {
	m.mu.RLock()
	conv, ok := m.conversations[scopedKey(userID, conversationID)]
	m.mu.RUnlock()
	if !ok {
		return Conversation{}, ErrNotFound
	}
	return conv, nil
}

// ListConversations 按更新时间倒序列出用户在目标工作区内的未删除会话。
func (m *MemoryStore) ListConversations(_ context.Context, userID, workspaceID string) ([]Conversation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Conversation, 0)
	for _, conv := range m.conversations {
		if conv.UserID == userID && conv.WorkspaceID == workspaceID && !conv.Deleted {
			out = append(out, conv)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// UpsertMessage 写入消息；超过 64 KiB 时自动卸至 S3 BlobSink。
func (m *MemoryStore) UpsertMessage(ctx context.Context, msg Message) error {
	return m.putConversationBlobChild(ctx, msg.UserID, msg.ConversationID, "messages", msg.ID, msg.Document, func(inline json.RawMessage, blobKey string) {
		msg.Document, msg.BlobKey = inline, blobKey
		m.messages[scopedKey(msg.UserID, msg.ID)] = msg
	})
}

// ListMessages 按序号升序读取会话消息，并透明回水卸载至 S3 的大体积正文。
func (m *MemoryStore) ListMessages(ctx context.Context, userID, conversationID string) ([]Message, error) {
	m.mu.RLock()
	var list []Message
	for _, msg := range m.messages {
		if msg.UserID == userID && msg.ConversationID == conversationID {
			list = append(list, msg)
		}
	}
	m.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Ordinal < list[j].Ordinal })
	for i := range list {
		hydrated, err := hydrateLargeJSON(ctx, m.blobs, list[i].Document, list[i].BlobKey)
		if err != nil {
			return nil, err
		}
		list[i].Document = hydrated
	}
	return list, nil
}

// AdmitTurn 原子校验会话不存在其他活跃轮次后再写入新轮次，复现多副本 PG 行锁互斥语义。
func (m *MemoryStore) AdmitTurn(_ context.Context, turn Turn) error {
	if !validChildIDs(turn.UserID, turn.ID, turn.ConversationID) {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.conversations[scopedKey(turn.UserID, turn.ConversationID)]; !ok {
		return ErrNotFound
	}
	if m.hasOtherActiveTurnLocked(turn.UserID, turn.ConversationID, turn.ID) {
		return ErrTurnActive
	}
	if turn.UpdatedAt.IsZero() {
		turn.UpdatedAt = time.Now().UTC()
	}
	m.turns[scopedKey(turn.UserID, turn.ID)] = turn
	return nil
}

func (m *MemoryStore) hasOtherActiveTurnLocked(userID, conversationID, turnID string) bool {
	for _, existing := range m.turns {
		if existing.UserID == userID && existing.ConversationID == conversationID &&
			existing.ID != turnID && IsActiveStatus(existing.Status) {
			return true
		}
	}
	return false
}

// UpsertTurn 更新已有轮次或离线导入历史终态轮次。
func (m *MemoryStore) UpsertTurn(_ context.Context, turn Turn) error {
	return m.putWithParentCheck(turn.UserID, turn.ID, turn.ConversationID, m.conversations, m.turns, turn)
}

// ListTurns 列出目标会话的全部轮次记录。
func (m *MemoryStore) ListTurns(_ context.Context, userID, conversationID string) ([]Turn, error) {
	return listFilteredByID(m, m.turns, func(t Turn) (string, bool) {
		return t.ID, t.UserID == userID && t.ConversationID == conversationID
	}), nil
}

// AppendEvent 追加事件；大载荷自动卸至 S3 BlobSink。
func (m *MemoryStore) AppendEvent(ctx context.Context, ev Event) error {
	return m.putConversationBlobChild(ctx, ev.UserID, ev.ConversationID, "events", ev.ID, ev.Payload, func(inline json.RawMessage, blobKey string) {
		ev.Payload, ev.BlobKey = inline, blobKey
		m.events[scopedKey(ev.UserID, ev.ID)] = ev
	})
}

// AppendEventSequenced 按会话原子分配递增 seq 后追加事件，返回实际持久化的事件快照。
func (m *MemoryStore) AppendEventSequenced(ctx context.Context, ev Event) (Event, error) {
	if !validChildIDs(ev.UserID, ev.ID, ev.ConversationID) {
		return Event{}, ErrInvalid
	}
	inline, blobKey, err := offloadLargeJSON(ctx, m.blobs, ev.UserID, "events", ev.ID, ev.Payload)
	if err != nil {
		return Event{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.conversations[scopedKey(ev.UserID, ev.ConversationID)]; !ok {
		return Event{}, ErrNotFound
	}
	if ev.Seq <= 0 {
		var maxSeq int64
		for _, existing := range m.events {
			if existing.UserID == ev.UserID && existing.ConversationID == ev.ConversationID && existing.Seq > maxSeq {
				maxSeq = existing.Seq
			}
		}
		ev.Seq = maxSeq + 1
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	stored := ev
	stored.Payload, stored.BlobKey = inline, blobKey
	m.events[scopedKey(ev.UserID, ev.ID)] = stored
	return ev, nil
}

// UpsertAuxiliary 幂等写入会话附属记录（提案、幂等键等）。
func (m *MemoryStore) UpsertAuxiliary(_ context.Context, rec AuxiliaryRecord) error {
	if strings.TrimSpace(rec.UserID) == "" || strings.TrimSpace(rec.TableKind) == "" || strings.TrimSpace(rec.RecordID) == "" {
		return ErrInvalid
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	key := strings.Join([]string{rec.UserID, rec.TableKind, rec.RecordID}, "\x00")
	m.mu.Lock()
	m.auxiliary[key] = rec
	m.mu.Unlock()
	return nil
}

// GetAuxiliary 读取单条会话附属记录。
func (m *MemoryStore) GetAuxiliary(_ context.Context, userID, tableKind, recordID string) (AuxiliaryRecord, error) {
	key := strings.Join([]string{userID, tableKind, recordID}, "\x00")
	m.mu.RLock()
	rec, ok := m.auxiliary[key]
	m.mu.RUnlock()
	if !ok {
		return AuxiliaryRecord{}, ErrNotFound
	}
	return rec, nil
}

// ListAuxiliaryByParent 列出指定父对象下的全部会话附属记录。
func (m *MemoryStore) ListAuxiliaryByParent(_ context.Context, userID, tableKind, parentID string) ([]AuxiliaryRecord, error) {
	return listFilteredByID(m, m.auxiliary, func(rec AuxiliaryRecord) (string, bool) {
		return rec.RecordID, rec.UserID == userID && rec.TableKind == tableKind && rec.ParentID == parentID
	}), nil
}

func (m *MemoryStore) putConversationBlobChild(
	ctx context.Context,
	userID, convID, category, id string,
	raw json.RawMessage,
	storeLocked func(inline json.RawMessage, blobKey string),
) error {
	if !validChildIDs(userID, id, convID) {
		return ErrInvalid
	}
	inline, blobKey, err := offloadLargeJSON(ctx, m.blobs, userID, category, id, raw)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.conversations[scopedKey(userID, convID)]; !ok {
		return ErrNotFound
	}
	storeLocked(inline, blobKey)
	return nil
}

// ListEvents 按 seq 升序读取会话事件并回水大载荷。
func (m *MemoryStore) ListEvents(ctx context.Context, userID, conversationID string, afterSeq int64) ([]Event, error) {
	m.mu.RLock()
	var out []Event
	for _, ev := range m.events {
		if ev.UserID == userID && ev.ConversationID == conversationID && ev.Seq > afterSeq {
			out = append(out, ev)
		}
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	for i := range out {
		hydrated, err := hydrateLargeJSON(ctx, m.blobs, out[i].Payload, out[i].BlobKey)
		if err != nil {
			return nil, err
		}
		out[i].Payload = hydrated
	}
	return out, nil
}

// UpsertProject 写入或更新工作区项目记录。
func (m *MemoryStore) UpsertProject(_ context.Context, p Project) error {
	if strings.TrimSpace(p.UserID) == "" || strings.TrimSpace(p.ID) == "" {
		return ErrInvalid
	}
	m.mu.Lock()
	m.projects[scopedKey(p.UserID, p.ID)] = p
	m.mu.Unlock()
	return nil
}

// UpsertProjectThread 写入或更新项目内 git worktree 线程元数据。
func (m *MemoryStore) UpsertProjectThread(_ context.Context, th ProjectThread) error {
	return m.putWithParentCheck(th.UserID, th.ID, th.ProjectID, m.projects, m.threads, th)
}

// ListProjectThreads 列出指定项目的全部线程记录。
func (m *MemoryStore) ListProjectThreads(_ context.Context, userID, projectID string) ([]ProjectThread, error) {
	return listFilteredByID(m, m.threads, func(th ProjectThread) (string, bool) {
		return th.ID, th.UserID == userID && th.ProjectID == projectID
	}), nil
}

func validChildIDs(userID, id, parentID string) bool {
	return strings.TrimSpace(userID) != "" && strings.TrimSpace(id) != "" && strings.TrimSpace(parentID) != ""
}

func putWithParent[P, C any](m *MemoryStore, userID, id, parentID string, parents map[string]P, target map[string]C, val C) error {
	if !validChildIDs(userID, id, parentID) {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := parents[scopedKey(userID, parentID)]; !ok {
		return ErrNotFound
	}
	target[scopedKey(userID, id)] = val
	return nil
}

func (m *MemoryStore) putWithParentCheck(userID, id, parentID string, parents, target, val any) error {
	switch p := parents.(type) {
	case map[string]Conversation:
		return putWithParent(m, userID, id, parentID, p, target.(map[string]Turn), val.(Turn))
	case map[string]Project:
		return putWithParent(m, userID, id, parentID, p, target.(map[string]ProjectThread), val.(ProjectThread))
	default:
		return ErrInvalid
	}
}

func listFilteredByID[T any](m *MemoryStore, src map[string]T, match func(T) (string, bool)) []T {
	m.mu.RLock()
	defer m.mu.RUnlock()
	type keyed struct {
		id  string
		val T
	}
	var items []keyed
	for _, v := range src {
		if id, ok := match(v); ok {
			items = append(items, keyed{id: id, val: v})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].id < items[j].id })
	out := make([]T, len(items))
	for i, it := range items {
		out[i] = it.val
	}
	return out
}

// UpsertGroupProjection 写入或更新群聊上下文投影。
func (m *MemoryStore) UpsertGroupProjection(_ context.Context, gp GroupProjection) error {
	if strings.TrimSpace(gp.UserID) == "" || strings.TrimSpace(gp.ConsumerID) == "" || strings.TrimSpace(gp.GroupID) == "" {
		return ErrInvalid
	}
	key := strings.Join([]string{gp.UserID, gp.ConsumerID, gp.GroupID, gp.TopicID}, "|")
	m.mu.Lock()
	m.groups[key] = gp
	m.mu.Unlock()
	return nil
}

// UpsertArchivedMetadata 写入或更新会话归档记录。
func (m *MemoryStore) UpsertArchivedMetadata(_ context.Context, am ArchivedMetadata) error {
	if strings.TrimSpace(am.UserID) == "" || strings.TrimSpace(am.Kind) == "" || strings.TrimSpace(am.Identity) == "" {
		return ErrInvalid
	}
	key := strings.Join([]string{am.UserID, am.Kind, am.Identity}, "|")
	m.mu.Lock()
	m.archives[key] = am
	m.mu.Unlock()
	return nil
}

// GetCutover 查询指定用户工作区的离线切流状态。
func (m *MemoryStore) GetCutover(_ context.Context, userID, workspaceID string) (CutoverRecord, bool, error) {
	m.mu.RLock()
	rec, ok := m.cutovers[scopedKey(userID, workspaceID)]
	m.mu.RUnlock()
	return rec, ok, nil
}

// SaveCutover 持久化工作区的离线切流状态。
func (m *MemoryStore) SaveCutover(_ context.Context, rec CutoverRecord) error {
	if strings.TrimSpace(rec.UserID) == "" || strings.TrimSpace(rec.WorkspaceID) == "" {
		return ErrInvalid
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	m.mu.Lock()
	m.cutovers[scopedKey(rec.UserID, rec.WorkspaceID)] = rec
	m.mu.Unlock()
	return nil
}

func scopedKey(a, b string) string { return a + "\x00" + b }

func offloadLargeJSON(
	ctx context.Context,
	blobs transcriptstore.BlobSink,
	userID, category, id string,
	raw json.RawMessage,
) (json.RawMessage, string, error) {
	if len(raw) <= InlinePayloadLimitBytes || blobs == nil {
		if len(raw) == 0 {
			return json.RawMessage(`{}`), "", nil
		}
		return raw, "", nil
	}
	key := fmt.Sprintf("ac/%s/%s/%s.json", userID, category, id)
	if err := blobs.PutSegment(ctx, key, raw); err != nil {
		return nil, "", err
	}
	return json.RawMessage(`{"_offloaded":true}`), key, nil
}

func hydrateLargeJSON(
	ctx context.Context,
	blobs transcriptstore.BlobSink,
	inline json.RawMessage,
	blobKey string,
) (json.RawMessage, error) {
	if strings.TrimSpace(blobKey) == "" {
		return inline, nil
	}
	if blobs == nil {
		return nil, fmt.Errorf("%w: blob sink required for key %s", ErrNotFound, blobKey)
	}
	rc, err := blobs.GetSegment(ctx, blobKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	raw, err := safeio.ReadAllLimit(rc, 128<<20)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}
