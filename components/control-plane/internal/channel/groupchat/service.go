package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/storepg"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Service 持有元数据连接与受控正文端口，无个人 Sandbox 依赖。
type Service struct {
	memory store.Store
	db     *pgxpool.Pool
	bodies BodyStore
}

// Migrate 仅由启动迁移门禁调用；Open 本身不修改 schema。
func Migrate(ctx context.Context, db *pgxpool.Pool) error {
	if db == nil {
		return ErrInvalid
	}
	_, err := db.Exec(ctx, schema+legacySchema+memorySchema+lifecycleSchema)
	return err
}

// Open 装配已经迁移完成的共享消息存储，不隐式执行 DDL。
func Open(db *pgxpool.Pool, bodies BodyStore) (*Service, error) {
	if db == nil || bodies == nil {
		return nil, ErrInvalid
	}
	return &Service{db: db, bodies: bodies}, nil
}

// New 是测试/独立嵌入场景的显式迁移与装配快捷入口；生产启动使用 Migrate + Open。
func New(ctx context.Context, db *pgxpool.Pool, bodies BodyStore) (*Service, error) {
	if err := Migrate(ctx, db); err != nil {
		return nil, err
	}
	return Open(db, bodies)
}
func valid(p iam.Principal) bool {
	return p.SubjectID != "" && (p.Status == "" || p.Status == iam.UserActive)
}
func hash(v any) string                       { b, _ := json.Marshal(v); return gc.Digest(b) }
func scope(g Group) string                    { return fmt.Sprintf("group:%s:history:%d", g.ID, g.Membership.HistoryFrom) }
func rollback(ctx context.Context, tx pgx.Tx) { _ = tx.Rollback(ctx) }

// authorized 在群行上锁，使授权检查、消息提交及撤权在同一事务顺序中线性化。
func (s *Service) authorized(ctx context.Context, tx pgx.Tx, p iam.Principal, id string, write bool) (Group, error) {
	var g Group
	if !valid(p) {
		return g, ErrForbidden
	}
	err := tx.QueryRow(ctx, `SELECT g.id,g.topic_id,g.name,g.owner_id,g.bound_workspace_id,g.shared_sandbox_enabled,g.audience_revision,t.generation,t.committed_seq,m.user_id,m.workspace_id,m.can_read,m.can_write,m.history_from FROM fusion_group_chats g JOIN fusion_group_topics t ON t.id=g.topic_id JOIN fusion_group_members m ON m.group_id=g.id AND m.user_id=$2 WHERE g.id=$1 FOR UPDATE OF g`, id, p.SubjectID).Scan(&g.ID, &g.TopicID, &g.Name, &g.OwnerID, &g.BoundWorkspaceID, &g.SharedSandboxEnabled, &g.AudienceRevision, &g.Generation, &g.CommittedSeq, &g.Membership.UserID, &g.Membership.WorkspaceID, &g.Membership.Read, &g.Membership.Write, &g.Membership.HistoryFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrForbidden
	}
	if err != nil {
		return g, err
	}
	if err := requireLiveGroup(ctx, tx, id); err != nil {
		return Group{}, err
	}
	if !g.Membership.Read || write && !g.Membership.Write || !p.CanAccessWorkspace(g.Membership.WorkspaceID) {
		return Group{}, ErrForbidden
	}
	var canonical string
	var mergedRevision int64
	err = tx.QueryRow(ctx, `SELECT group_id,canonical_audience_revision FROM fusion_group_aliases WHERE alias_group_id=$1`, id).Scan(&canonical, &mergedRevision)
	if err == nil {
		// 旧执行仍能读取原冻结日志，但统一群撤权也必须作用于旧URL和快照入口。
		current, checkErr := s.authorized(ctx, tx, p, canonical, write)
		if checkErr != nil {
			return Group{}, checkErr
		}
		// 旧快照水位不能直接换算为统一日志水位。收窄历史授权后拒绝旧入口，
		// 用户需要在当前统一群重新发起，防止旧快照绕过撤权。
		if current.Membership.HistoryFrom > 1 {
			return Group{}, ErrForbidden
		}
		if current.AudienceRevision != mergedRevision {
			return Group{}, ErrConflict
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Group{}, err
	}
	g.Members = []Member{g.Membership}
	g.ProjectionScope = scope(g)
	return g, nil
}

// Create 建立群及默认话题，同 owner/key 异 payload 拒绝。创建者休眠不影响成员读取。
func (s *Service) Create(ctx context.Context, p iam.Principal, r CreateRequest) (Group, error) {
	if !valid(p) || !p.CanAccessWorkspace(r.WorkspaceID) {
		return Group{}, ErrForbidden
	}
	if strings.TrimSpace(r.Name) == "" || len(r.Name) > 200 || r.IdempotencyKey == "" {
		return Group{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Group{}, err
	}
	defer rollback(ctx, tx)
	digest := hash(r)
	id, topic, gen := uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_chats(id,topic_id,name,owner_id,bound_workspace_id,create_key,create_digest) VALUES($1,$2,$3,$4,$7,$5,$6) ON CONFLICT(owner_id,create_key) DO NOTHING`, id, topic, r.Name, p.SubjectID, r.IdempotencyKey, digest, r.WorkspaceID)
	if err != nil {
		return Group{}, err
	}
	var prior string
	err = tx.QueryRow(ctx, `SELECT id,create_digest FROM fusion_group_chats WHERE owner_id=$1 AND create_key=$2`, p.SubjectID, r.IdempotencyKey).Scan(&id, &prior)
	if err != nil {
		return Group{}, err
	}
	if prior != digest {
		return Group{}, ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_topics(id,group_id,external_thread_id,generation) SELECT topic_id,id,'',$2 FROM fusion_group_chats WHERE id=$1 ON CONFLICT DO NOTHING`, id, gen)
	if err != nil {
		return Group{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_members(group_id,user_id,workspace_id,can_read,can_write) VALUES($1,$2,$3,true,true) ON CONFLICT DO NOTHING`, id, p.SubjectID, r.WorkspaceID)
	if err != nil {
		return Group{}, err
	}
	g, err := s.authorized(ctx, tx, p, id, false)
	if err != nil {
		return Group{}, err
	}
	return g, tx.Commit(ctx)
}

// SetMember 仅群创建者管理群授权；目标 Workspace 不赋予管理员资源访问权，成员访问时仍检查本人 IAM。
func (s *Service) SetMember(ctx context.Context, p iam.Principal, r MemberRequest) (Group, error) {
	if r.Member.UserID == "" || r.Member.WorkspaceID == "" || r.Member.HistoryFrom < 1 || r.Member.Write && !r.Member.Read {
		return Group{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Group{}, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, r.GroupChatID, false)
	if err != nil {
		return Group{}, err
	}
	var canonical string
	if err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=$1`, g.ID).Scan(&canonical); err == nil {
		return Group{}, ErrConflict
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Group{}, err
	}
	if g.OwnerID != p.SubjectID {
		return Group{}, ErrForbidden
	}
	if g.AudienceRevision != r.ExpectedRevision {
		return Group{}, ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_members(group_id,user_id,workspace_id,can_read,can_write,history_from) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(group_id,user_id) DO UPDATE SET workspace_id=excluded.workspace_id,can_read=excluded.can_read,can_write=excluded.can_write,history_from=excluded.history_from`, g.ID, r.Member.UserID, r.Member.WorkspaceID, r.Member.Read, r.Member.Write, r.Member.HistoryFrom)
	if err != nil {
		return Group{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_member_history(topic_id,user_id,history_from) SELECT id,$2,$3 FROM fusion_group_topics WHERE group_id=$1 ON CONFLICT(topic_id,user_id) DO UPDATE SET history_from=excluded.history_from`, g.ID, r.Member.UserID, r.Member.HistoryFrom)
	if err != nil {
		return Group{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_group_chats SET audience_revision=audience_revision+1 WHERE id=$1`, g.ID)
	if err != nil {
		return Group{}, err
	}
	g.AudienceRevision++
	return g, tx.Commit(ctx)
}
func (s *Service) Get(ctx context.Context, p iam.Principal, id string) (Group, error) {
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return Group{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, id, false)
	if e != nil {
		return g, e
	}
	var c Channel
	e = tx.QueryRow(ctx, `SELECT provider,installation_id,external_group_id,namespace_id,channel_kind,connection_id,agent_id,is_primary_collector,group_all_msg_verified,explicit_link FROM fusion_group_channels WHERE group_id=$1 ORDER BY is_primary_collector DESC,(installation_id LIKE 'installation:%') DESC,installation_id LIMIT 1`, id).Scan(&c.Provider, &c.InstallationID, &c.ExternalGroupID, &c.NamespaceID, &c.ChannelKind, &c.ConnectionID, &c.AgentID, &c.IsPrimaryCollector, &c.GroupAllMsgVerified, &c.ExplicitLink)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return g, e
	}
	if e == nil {
		g.Channel = &c
	}
	e = tx.QueryRow(ctx, `SELECT a.group_id,t.topic_id FROM fusion_group_aliases a JOIN fusion_group_topic_aliases t ON t.alias_topic_id=$2 WHERE a.alias_group_id=$1`, id, g.TopicID).Scan(&g.CanonicalGroupChatID, &g.CanonicalTopicID)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return g, e
	}
	rows, e := tx.Query(ctx, `SELECT user_id,workspace_id,can_read,can_write,history_from FROM fusion_group_members WHERE group_id=$1 AND can_read ORDER BY user_id`, id)
	if e != nil {
		return g, e
	}
	g.Members = []Member{}
	for rows.Next() {
		var m Member
		if e = rows.Scan(&m.UserID, &m.WorkspaceID, &m.Read, &m.Write, &m.HistoryFrom); e != nil {
			rows.Close()
			return g, e
		}
		g.Members = append(g.Members, m)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return g, e
	}
	topics, e := tx.Query(ctx, `SELECT id,group_id,external_thread_id,generation,committed_seq FROM fusion_group_topics WHERE group_id=$1 ORDER BY id`, id)
	if e != nil {
		return g, e
	}
	g.Topics = []Topic{}
	for topics.Next() {
		var topic Topic
		if e = topics.Scan(&topic.ID, &topic.GroupChatID, &topic.ExternalThreadID, &topic.Generation, &topic.CommittedSeq); e != nil {
			topics.Close()
			return g, e
		}
		g.Topics = append(g.Topics, topic)
	}
	topics.Close()
	if e = topics.Err(); e != nil {
		return g, e
	}
	return g, tx.Commit(ctx)
}
func (s *Service) List(ctx context.Context, p iam.Principal, page, size int, search ...string) ([]Group, int, error) {
	if !valid(p) {
		return nil, 0, ErrForbidden
	}
	query, err := groupListQuery(page, size, search)
	if err != nil {
		return nil, 0, err
	}
	ids, e := s.groupListIDs(ctx, p, query)
	if e != nil {
		return nil, 0, e
	}
	out := []Group{}
	start := (page - 1) * size
	if start < 0 {
		return nil, 0, ErrInvalid
	}
	for i := start; i < len(ids) && i < start+size; i++ {
		g, err := s.Get(ctx, p, ids[i])
		if err != nil {
			return nil, 0, err
		}
		out = append(out, g)
	}
	return out, len(ids), nil
}

func groupListQuery(page, size int, search []string) (string, error) {
	if page < 1 || size < 1 || size > 100 || len(search) > 1 {
		return "", ErrInvalid
	}
	query := ""
	if len(search) == 1 {
		query = strings.TrimSpace(search[0])
	}
	if len(query) > 200 {
		return "", ErrInvalid
	}
	return query, nil
}
func (s *Service) groupListIDs(ctx context.Context, p iam.Principal, query string) ([]string, error) {
	rows, e := s.db.Query(ctx, `SELECT g.id,m.workspace_id FROM fusion_group_chats g JOIN fusion_group_members m ON m.group_id=g.id WHERE m.user_id=$1 AND m.can_read AND ($2='' OR strpos(lower(g.name),lower($2))>0) AND NOT EXISTS(SELECT 1 FROM fusion_group_aliases a WHERE a.alias_group_id=g.id) ORDER BY g.id`, p.SubjectID, query)
	if e != nil {
		return nil, e
	}
	var ids []string
	for rows.Next() {
		var id, w string
		if e = rows.Scan(&id, &w); e != nil {
			rows.Close()
			return nil, e
		}
		if p.CanAccessWorkspace(w) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return nil, e
	}
	return ids, nil
}

// SetMemoryStore 绑定群记忆底层存储（PostgreSQL 下支持与群聊消息同事务提交）。
func (s *Service) SetMemoryStore(memoryStore store.Store) error {
	if memoryStore == nil {
		return ErrInvalid
	}
	s.memory = memoryStore
	return nil
}

func (s *Service) memoryForTx(tx pgx.Tx) store.Store {
	if s.memory == nil || tx == nil {
		return s.memory
	}
	if pgStore, ok := s.memory.(*storepg.Store); ok {
		return pgStore.WithTx(tx)
	}
	return s.memory
}
