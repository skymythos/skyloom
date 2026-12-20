package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MemorySource 固定来源修订；来源被撤回、修订或超出成员历史范围时不再公开记忆。
type MemorySource struct {
	MessageID string `json:"messageId"`
	TopicID   string `json:"topicId"`
	Revision  int64  `json:"revision"`
	Seq       int64  `json:"seq"`
	Digest    string `json:"digest"`
}
type Memory struct {
	ID          string       `json:"id"`
	GroupChatID string       `json:"groupChatId"`
	Title       string       `json:"title"`
	Body        string       `json:"body"`
	Revision    int64        `json:"revision"`
	Source      MemorySource `json:"source"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

// RememberRequest 仅供可信群执行工具使用；Web 不提供记忆写入接口。
// 新建 ID 为空、ExpectedRevision=0；修订须提供已有 ID 与版本，重放复用请求键。
type RememberRequest struct {
	GroupChatID, ID, Title, Body string
	ExpectedRevision             int64
	Source                       MemorySource
	IdempotencyKey               string
}

const memorySchema = `
CREATE TABLE IF NOT EXISTS fusion_group_memory_refs (
 group_id text NOT NULL REFERENCES fusion_group_chats(id),id text NOT NULL,revision bigint NOT NULL,
 body_key text NOT NULL,digest text NOT NULL,PRIMARY KEY(group_id,id)
);
CREATE TABLE IF NOT EXISTS fusion_group_memory_requests (
 group_id text NOT NULL REFERENCES fusion_group_chats(id),request_key text NOT NULL,request_digest text NOT NULL,
 body_key text NOT NULL,digest text NOT NULL,PRIMARY KEY(group_id,request_key)
);`

// Remember 在群锁内校验来源、CAS 与幂等，再提交 Mem0 引用。
// user-a 的消息版本 1 可沉淀；来源已修订或 ExpectedRevision 过期返回 ErrConflict。
func (s *Service) Remember(ctx context.Context, p iam.Principal, r RememberRequest) (Memory, error) {
	if !validRememberRequest(r) {
		return Memory{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Memory{}, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, r.GroupChatID, true)
	if err != nil {
		return Memory{}, err
	}
	if err = memoryWritableIdentity(ctx, tx, g.ID); err != nil {
		return Memory{}, err
	}
	r.GroupChatID = g.ID
	if err = s.memorySource(ctx, tx, g, r.Source); err != nil {
		return Memory{}, err
	}
	prior, found, err := s.memoryReplay(ctx, tx, r)
	if err != nil {
		return Memory{}, err
	}
	if found {
		return prior, tx.Commit(ctx)
	}
	revision, existingNativeID, err := memoryRevision(ctx, tx, &r)
	if err != nil {
		return Memory{}, err
	}
	memory := Memory{ID: r.ID, GroupChatID: g.ID, Title: strings.TrimSpace(r.Title), Body: r.Body, Revision: revision + 1, Source: r.Source, UpdatedAt: time.Now().UTC()}
	if err = s.saveMemory(ctx, tx, r, memory, existingNativeID); err != nil {
		return Memory{}, err
	}
	return memory, tx.Commit(ctx)
}

func lockWritableGroupForMemory(ctx context.Context, tx pgx.Tx, groupID string) error {
	if _, err := tx.Exec(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, groupID); err != nil {
		return err
	}
	if err := requireLiveGroup(ctx, tx, groupID); err != nil {
		return err
	}
	return memoryWritableIdentity(ctx, tx, groupID)
}

func (s *Service) RememberAsSystem(ctx context.Context, r RememberRequest, minHistoryFrom int64) (Memory, error) {
	groupID := strings.TrimSpace(r.GroupChatID)
	if !validRememberRequest(r) || groupID == "" {
		return Memory{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Memory{}, err
	}
	defer rollback(ctx, tx)
	if err = lockWritableGroupForMemory(ctx, tx, groupID); err != nil {
		return Memory{}, err
	}
	r.GroupChatID = groupID
	if err = s.memorySourceForHistoryFrom(ctx, tx, groupID, r.Source, max(minHistoryFrom, 1)); err != nil {
		return Memory{}, err
	}
	memory, err := s.upsertSystemMemoryInTx(ctx, tx, r)
	if err != nil {
		return Memory{}, err
	}
	return memory, tx.Commit(ctx)
}

func (s *Service) upsertSystemMemoryInTx(ctx context.Context, tx pgx.Tx, r RememberRequest) (Memory, error) {
	prior, found, err := s.memoryReplay(ctx, tx, r)
	if err != nil || found {
		return prior, err
	}
	revision, existingNativeID, err := memoryRevision(ctx, tx, &r)
	if err != nil {
		return Memory{}, err
	}
	memory := Memory{ID: r.ID, GroupChatID: r.GroupChatID, Title: strings.TrimSpace(r.Title), Body: r.Body, Revision: revision + 1, Source: r.Source, UpdatedAt: time.Now().UTC()}
	return memory, s.saveMemory(ctx, tx, r, memory, existingNativeID)
}

func resolveTopicMinHistoryFrom(ctx context.Context, tx pgx.Tx, groupID, topicID string, minHistoryFrom int64) (int64, error) {
	var topicHistoryFrom int64 = 1
	err := tx.QueryRow(ctx, `SELECT COALESCE(c.history_from,1) FROM fusion_group_topics t LEFT JOIN fusion_group_collection_topics c ON c.topic_id=t.id WHERE t.id=$1 AND t.group_id=$2`, topicID, groupID).Scan(&topicHistoryFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return max(minHistoryFrom, topicHistoryFrom, 1), nil
}

func (s *Service) memorySourceForHistoryFrom(ctx context.Context, tx pgx.Tx, groupID string, source MemorySource, minHistoryFrom int64) error {
	if !validMemorySource(source) {
		return ErrInvalid
	}
	effectiveMin, err := resolveTopicMinHistoryFrom(ctx, tx, groupID, source.TopicID, minHistoryFrom)
	if err != nil {
		return err
	}
	var revision, seq int64
	var digest, bodyKey string
	var deleted bool
	err = tx.QueryRow(ctx, `SELECT revision,seq,digest,body_key,deleted FROM fusion_group_events WHERE group_id=$1 AND topic_id=$2 AND message_id=$3 ORDER BY revision DESC LIMIT 1`, groupID, source.TopicID, source.MessageID).Scan(&revision, &seq, &digest, &bodyKey, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if deleted || seq < effectiveMin {
		return ErrForbidden
	}
	return s.verifyMemorySourceBody(ctx, source, revision, seq, bodyKey, digest)
}

func (s *Service) verifyMemorySourceBody(ctx context.Context, source MemorySource, revision, seq int64, bodyKey, digest string) error {
	event, err := s.readEvent(ctx, bodyKey, digest)
	if err != nil {
		return err
	}
	if event.Deleted {
		return ErrForbidden
	}
	if !matchesMemorySource(source, revision, seq, event.Digest) {
		return ErrConflict
	}
	return nil
}

func (s *Service) memorySource(ctx context.Context, tx pgx.Tx, g Group, source MemorySource) error {
	if !validMemorySource(source) {
		return ErrInvalid
	}
	topic, err := s.selectTopic(ctx, tx, g, source.TopicID)
	if err != nil {
		return err
	}
	var revision, seq int64
	var digest, bodyKey string
	var deleted bool
	err = tx.QueryRow(ctx, `SELECT revision,seq,digest,body_key,deleted FROM fusion_group_events WHERE group_id=$1 AND topic_id=$2 AND message_id=$3 ORDER BY revision DESC LIMIT 1`, g.ID, source.TopicID, source.MessageID).Scan(&revision, &seq, &digest, &bodyKey, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if deleted || seq < topic.Membership.HistoryFrom {
		return ErrForbidden
	}
	event, err := s.readEvent(ctx, bodyKey, digest)
	if err != nil {
		return err
	}
	if !matchesMemorySource(source, revision, seq, event.Digest) {
		return ErrConflict
	}
	return nil
}

func (s *Service) memoryReplay(ctx context.Context, tx pgx.Tx, r RememberRequest) (Memory, bool, error) {
	var key, digest, requestDigest string
	err := tx.QueryRow(ctx, `SELECT body_key,digest,request_digest FROM fusion_group_memory_requests WHERE group_id=$1 AND request_key=$2`, r.GroupChatID, r.IdempotencyKey).Scan(&key, &digest, &requestDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return Memory{}, false, nil
	}
	if err != nil {
		return Memory{}, false, err
	}
	if hash(r) != requestDigest {
		return Memory{}, false, ErrConflict
	}
	value, err := s.readMemory(ctx, key, digest)
	return value, true, err
}
func (s *Service) saveMemory(ctx context.Context, tx pgx.Tx, r RememberRequest, m Memory, existingNativeID string) error {
	if s.memory == nil {
		return ErrWaitingContext
	}
	targetStore := s.memoryForTx(tx)
	target := groupMemoryScope(m.GroupChatID)
	nativeID, recovered, err := recoverGroupMemoryDelivery(ctx, targetStore, target, r.IdempotencyKey, m)
	if err != nil {
		return err
	}
	m = recovered
	if nativeID == "" {
		projection := m
		projection.Body = ""
		metadata := map[string]any{"group": projection, "enabled": true, "delivery_id": r.IdempotencyKey}
		if existingNativeID != "" {
			// 先完成可拒绝的 SQL 写入，避免非事务驱动下回执失败覆盖仍在引用的正文。
			if err = writeGroupMemoryRefs(ctx, tx, r, m, existingNativeID); err != nil {
				return err
			}
			_, err = persistGroupMemoryEntry(ctx, targetStore, target, existingNativeID, m, metadata)
			return err
		}
		if nativeID, err = persistGroupMemoryEntry(ctx, targetStore, target, existingNativeID, m, metadata); err != nil {
			return err
		}
	}
	return writeGroupMemoryRefs(ctx, tx, r, m, nativeID)
}

func recoverGroupMemoryDelivery(ctx context.Context, targetStore store.Store, target store.Scope, idempotencyKey string, m Memory) (string, Memory, error) {
	cursor := ""
	for {
		page, err := targetStore.ListPage(ctx, target, store.ListQuery{
			Cursor:        cursor,
			Size:          store.DefaultListPageSize,
			Filters:       map[string]any{"delivery_id": idempotencyKey},
			IncludeHidden: true,
		})
		if err != nil {
			return "", m, err
		}
		for _, doc := range page.Items {
			if doc.Metadata["delivery_id"] != idempotencyKey {
				continue
			}
			var old Memory
			oldRaw, _ := json.Marshal(doc.Metadata["group"])
			_ = json.Unmarshal(oldRaw, &old)
			if old.ID != m.ID || doc.BodyMarkdown != m.Body {
				return "", m, ErrConflict
			}
			// 业务事务失败后复用已提交的原生对象，保留第一次写入的时间。
			m.UpdatedAt = old.UpdatedAt
			return doc.ID, m, nil
		}
		if page.NextCursor == "" {
			return "", m, nil
		}
		cursor = page.NextCursor
	}
}

func writeGroupMemoryRefs(ctx context.Context, tx pgx.Tx, r RememberRequest, m Memory, nativeID string) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	digest := gc.Digest(raw)
	keyRaw, _ := json.Marshal([]string{m.GroupChatID, nativeID})
	key := string(keyRaw)
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_memory_refs(group_id,id,revision,body_key,digest) VALUES($1,$2,$3,$4,$5) ON CONFLICT(group_id,id) DO UPDATE SET revision=excluded.revision,body_key=excluded.body_key,digest=excluded.digest`, m.GroupChatID, m.ID, m.Revision, key, digest)
	if err != nil {
		return err
	}
	// 新建的派生 ID 不属于原请求，幂等摘要必须保持原始输入。
	if r.ExpectedRevision == 0 {
		r.ID = ""
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_memory_requests(group_id,request_key,request_digest,body_key,digest) VALUES($1,$2,$3,$4,$5)`, m.GroupChatID, r.IdempotencyKey, hash(r), key, digest)
	return err
}

func persistGroupMemoryEntry(ctx context.Context, targetStore store.Store, target store.Scope, existingNativeID string, m Memory, metadata map[string]any) (string, error) {
	id := existingNativeID
	vpath := ""
	var expectedRev uint64
	if id != "" {
		existing, err := targetStore.GetByID(ctx, target, id)
		if err != nil {
			return "", err
		}
		vpath = existing.VirtualPath
		expectedRev = existing.Revision
	} else {
		id = uuid.NewString()
		vpath = "topics/" + id + ".md"
	}
	saved, err := targetStore.Upsert(ctx, store.UpsertCommand{
		Scope:            target,
		ExpectedRevision: expectedRev,
		Actor:            store.Actor{ID: target.Owner, Role: "groupchat"},
		Document: store.Document{
			ID:           id,
			Level:        store.LevelTopic,
			VirtualPath:  vpath,
			Title:        m.Title,
			Type:         store.TypeFact,
			Status:       store.StatusActive,
			TrustTier:    store.TrustTaskEvidence,
			Enabled:      true,
			BodyMarkdown: m.Body,
			Metadata:     metadata,
			SourceRef: map[string]any{
				"source_seq": m.Source.Seq,
				"message_id": m.Source.MessageID,
				"topic_id":   m.Source.TopicID,
			},
		},
	})
	if err != nil {
		return "", err
	}
	return saved.ID, nil
}

func groupMemoryScope(id string) store.Scope {
	return store.Scope{Owner: "group:" + id, Agent: "group", AudienceKind: "group", AudienceID: id, Kind: "groupchat"}.Normalize()
}

func (s *Service) readMemory(ctx context.Context, key, digest string) (Memory, error) {
	var locator []string
	if json.Unmarshal([]byte(key), &locator) != nil || len(locator) != 2 || s.memory == nil {
		return Memory{}, ErrWaitingContext
	}
	doc, err := s.memory.GetByID(ctx, groupMemoryScope(locator[0]), locator[1])
	if err != nil {
		return Memory{}, err
	}
	var value Memory
	raw, _ := json.Marshal(doc.Metadata["group"])
	if json.Unmarshal(raw, &value) != nil || value.GroupChatID != locator[0] {
		return Memory{}, ErrConflict
	}
	value.Body = doc.BodyMarkdown
	raw, _ = json.Marshal(value)
	if gc.Digest(raw) != digest {
		return Memory{}, ErrConflict
	}
	return value, nil
}

// memoryRevision 在同一群锁内检查 CAS、解析待修订的原生条目主键，并限制有效记忆数量防止工具无界写入。
func memoryRevision(ctx context.Context, tx pgx.Tx, r *RememberRequest) (int64, string, error) {
	if r.ID == "" {
		if err := assignNewGroupMemoryID(ctx, tx, r); err != nil {
			return 0, "", err
		}
	}
	var revision int64
	var bodyKey string
	err := tx.QueryRow(ctx, `SELECT revision, body_key FROM fusion_group_memory_refs WHERE group_id=$1 AND id=$2`, r.GroupChatID, r.ID).Scan(&revision, &bodyKey)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", err
	}
	if revision != r.ExpectedRevision {
		return 0, "", ErrConflict
	}
	nativeID, err := parseGroupMemoryNativeID(r.GroupChatID, bodyKey)
	if err != nil {
		return 0, "", err
	}
	return revision, nativeID, nil
}

func assignNewGroupMemoryID(ctx context.Context, tx pgx.Tx, r *RememberRequest) error {
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM fusion_group_memory_refs WHERE group_id=$1`, r.GroupChatID).Scan(&count); err != nil {
		return err
	}
	if count >= 200 {
		return ErrInvalid
	}
	r.ID = "memory-" + hash([]string{r.GroupChatID, r.IdempotencyKey})[:32]
	return nil
}

func parseGroupMemoryNativeID(groupID, bodyKey string) (string, error) {
	if bodyKey == "" {
		return "", nil
	}
	var locator []string
	if json.Unmarshal([]byte(bodyKey), &locator) != nil || len(locator) != 2 || locator[0] != groupID || locator[1] == "" {
		return "", ErrWaitingContext
	}
	return locator[1], nil
}

func validRememberRequest(r RememberRequest) bool {
	return validRememberText(r.Title, r.Body) && r.IdempotencyKey != "" && len(r.IdempotencyKey) <= 200 && len(r.ID) <= 200 && r.ExpectedRevision >= 0 && ((r.ID == "") == (r.ExpectedRevision == 0))
}
func validRememberText(title, body string) bool {
	return strings.TrimSpace(title) != "" && len(title) <= 240 && strings.TrimSpace(body) != "" && len(body) <= 32<<10
}
func validMemorySource(source MemorySource) bool {
	return source.MessageID != "" && source.TopicID != "" && source.Revision > 0 && source.Seq > 0 && source.Digest != ""
}

func matchesMemorySource(source MemorySource, revision, seq int64, digest string) bool {
	return source.Revision == revision && source.Seq == seq && source.Digest == digest
}

// memoryWritableIdentity 拒绝向已隐藏的旧 alias 新写记忆；旧执行不能制造失去目录入口的资产。
func memoryWritableIdentity(ctx context.Context, tx pgx.Tx, groupID string) error {
	var aliased bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_aliases WHERE alias_group_id=$1)`, groupID).Scan(&aliased); err != nil {
		return err
	}
	if aliased {
		return ErrConflict
	}
	return nil
}
