package groupchat

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// GetTopic 只读取当前授权与话题水位，不读取消息正文；供冻结上下文的后续权限复核。
func (s *Service) GetTopic(ctx context.Context, p iam.Principal, groupID, topicID string) (Group, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Group{}, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, groupID, false)
	if err != nil {
		return Group{}, err
	}
	g, err = s.selectTopic(ctx, tx, g, topicID)
	if err != nil {
		return Group{}, err
	}
	return g, tx.Commit(ctx)
}

// selectTopic 必须在群授权锁内调用，防止使用另一个群的 topic 越权读取。
func (s *Service) selectTopic(ctx context.Context, tx pgx.Tx, g Group, id string) (Group, error) {
	if id == "" {
		id = g.TopicID
	}
	e := tx.QueryRow(ctx, `SELECT t.id,t.generation,t.committed_seq,COALESCE(h.history_from,$4) FROM fusion_group_topics t LEFT JOIN fusion_group_member_history h ON h.topic_id=t.id AND h.user_id=$3 WHERE t.id=$1 AND t.group_id=$2`, id, g.ID, g.Membership.UserID, g.Membership.HistoryFrom).Scan(&g.TopicID, &g.Generation, &g.CommittedSeq, &g.Membership.HistoryFrom)
	if errors.Is(e, pgx.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	if e != nil {
		return Group{}, e
	}
	e = tx.QueryRow(ctx, `SELECT a.group_id,t.topic_id FROM fusion_group_aliases a JOIN fusion_group_topic_aliases t ON t.alias_topic_id=$2 WHERE a.alias_group_id=$1`, g.ID, g.TopicID).Scan(&g.CanonicalGroupChatID, &g.CanonicalTopicID)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return Group{}, e
	}
	if g.CanonicalTopicID != "" {
		var historyFrom int64
		e = tx.QueryRow(ctx, `SELECT COALESCE(h.history_from,m.history_from) FROM fusion_group_members m LEFT JOIN fusion_group_member_history h ON h.user_id=m.user_id AND h.topic_id=$3 WHERE m.group_id=$1 AND m.user_id=$2`, g.CanonicalGroupChatID, g.Membership.UserID, g.CanonicalTopicID).Scan(&historyFrom)
		if e != nil {
			return Group{}, e
		}
		if historyFrom > 1 {
			return Group{}, ErrForbidden
		}
	}
	g.ProjectionScope = scope(g)
	return g, nil
}

// EnsureTopic 只供可信供应商适配器将真实 thread 映射到稳定话题。空 thread 返回默认群话题。
func (s *Service) EnsureTopic(ctx context.Context, p iam.Principal, groupID, externalThreadID string) (Topic, error) {
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return Topic{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, groupID, true)
	if e != nil {
		return Topic{}, e
	}
	if len(externalThreadID) > 500 {
		return Topic{}, ErrInvalid
	}
	tag, e := tx.Exec(ctx, `INSERT INTO fusion_group_topics(id,group_id,external_thread_id,generation) VALUES($1,$2,$3,$4) ON CONFLICT(group_id,external_thread_id) DO NOTHING`, uuid.NewString(), g.ID, externalThreadID, uuid.NewString())
	if e != nil {
		return Topic{}, e
	}
	if tag.RowsAffected() == 1 {
		_, e = tx.Exec(ctx, `INSERT INTO fusion_group_member_history(topic_id,user_id,history_from) SELECT t.id,m.user_id,1 FROM fusion_group_topics t JOIN fusion_group_members m ON m.group_id=t.group_id WHERE t.group_id=$1 AND t.external_thread_id=$2 ON CONFLICT DO NOTHING`, g.ID, externalThreadID)
		if e != nil {
			return Topic{}, e
		}
	}
	var topic Topic
	e = tx.QueryRow(ctx, `SELECT id,group_id,external_thread_id,generation,committed_seq FROM fusion_group_topics WHERE group_id=$1 AND external_thread_id=$2`, g.ID, externalThreadID).Scan(&topic.ID, &topic.GroupChatID, &topic.ExternalThreadID, &topic.Generation, &topic.CommittedSeq)
	if e != nil {
		return topic, e
	}
	return topic, tx.Commit(ctx)
}
func (s *Service) deliveryTopic(ctx context.Context, groupID string, ids []string) (string, error) {
	if len(ids) > 1 {
		return "", ErrInvalid
	}
	if len(ids) == 1 && ids[0] != "" {
		var id string
		e := s.db.QueryRow(ctx, `SELECT id FROM fusion_group_topics WHERE id=$1 AND group_id=$2`, ids[0], groupID).Scan(&id)
		if errors.Is(e, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return id, e
	}
	var id string
	e := s.db.QueryRow(ctx, `SELECT topic_id FROM fusion_group_chats WHERE id=$1`, groupID).Scan(&id)
	return id, e
}

func resolveCanonicalLiveGroup(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	if err := requireLiveGroup(ctx, tx, id); err != nil {
		return "", err
	}
	var canonical string
	err := tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=$1`, id).Scan(&canonical)
	if errors.Is(err, pgx.ErrNoRows) || canonical == "" {
		return id, nil
	}
	if err != nil {
		return "", err
	}
	if err = requireLiveGroup(ctx, tx, canonical); err != nil {
		return "", err
	}
	return canonical, nil
}

func scanSystemGroupChannels(ctx context.Context, tx pgx.Tx, id string) ([]Channel, error) {
	rows, err := tx.Query(ctx, `SELECT provider,installation_id,external_group_id,namespace_id,channel_kind,connection_id,agent_id,is_primary_collector,group_all_msg_verified,explicit_link FROM fusion_group_channels WHERE group_id=$1 ORDER BY is_primary_collector DESC,provider,installation_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		if err = rows.Scan(&c.Provider, &c.InstallationID, &c.ExternalGroupID, &c.NamespaceID, &c.ChannelKind, &c.ConnectionID, &c.AgentID, &c.IsPrimaryCollector, &c.GroupAllMsgVerified, &c.ExplicitLink); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) GetSystemGroup(ctx context.Context, id string) (SystemGroup, error) {
	if strings.TrimSpace(id) == "" {
		return SystemGroup{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return SystemGroup{}, err
	}
	defer rollback(ctx, tx)
	id, err = resolveCanonicalLiveGroup(ctx, tx, id)
	if err != nil {
		return SystemGroup{}, err
	}
	var out SystemGroup
	err = tx.QueryRow(ctx, `SELECT g.id,g.topic_id,g.name,g.owner_id,g.bound_workspace_id,g.shared_sandbox_enabled,g.audience_revision,t.committed_seq FROM fusion_group_chats g JOIN fusion_group_topics t ON t.id=g.topic_id WHERE g.id=$1`, id).Scan(&out.ID, &out.TopicID, &out.Name, &out.OwnerID, &out.BoundWorkspaceID, &out.SharedSandboxEnabled, &out.AudienceRevision, &out.CommittedSeq)
	if errors.Is(err, pgx.ErrNoRows) {
		return SystemGroup{}, ErrNotFound
	}
	if err != nil {
		return SystemGroup{}, err
	}
	out.Channels, err = scanSystemGroupChannels(ctx, tx, id)
	if err != nil {
		return SystemGroup{}, err
	}
	return out, tx.Commit(ctx)
}

func canManageWorkspacePrincipal(p iam.Principal, workspaceID string) bool {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" || !valid(p) || p.IsService() {
		return false
	}
	if p.PlatformRole == iam.PlatformRoleAdmin {
		return true
	}
	for _, m := range p.Memberships {
		if m.WorkspaceID == workspaceID && m.Role == iam.WorkspaceAdmin {
			return true
		}
	}
	return false
}

func canMutateGroupSettings(p iam.Principal, ownerID, currentBoundWS, nextBoundWS string) bool {
	if ownerID != "" && ownerID == p.SubjectID {
		return true
	}
	if currentBoundWS != "" && canManageWorkspacePrincipal(p, currentBoundWS) {
		return true
	}
	return ownerID == "" && currentBoundWS == "" && nextBoundWS != "" && canManageWorkspacePrincipal(p, nextBoundWS)
}

func authorizeGroupSettingsMutation(p iam.Principal, ownerID, currentBoundWS, nextBoundWS string) (string, error) {
	if !canMutateGroupSettings(p, ownerID, currentBoundWS, nextBoundWS) {
		return "", ErrForbidden
	}
	if nextBoundWS != "" && nextBoundWS != currentBoundWS && !p.CanAccessWorkspace(nextBoundWS) {
		return "", ErrForbidden
	}
	if ownerID == "" && nextBoundWS != "" {
		ownerID = p.SubjectID
	}
	return ownerID, nil
}

func ensureGroupSettingsMember(ctx context.Context, tx pgx.Tx, p iam.Principal, groupID, topicID, nextBoundWS string, committedSeq int64) error {
	memberWS := nextBoundWS
	if memberWS == "" {
		for _, m := range p.Memberships {
			if m.WorkspaceID != "" {
				memberWS = m.WorkspaceID
				break
			}
		}
	}
	if memberWS == "" {
		return nil
	}
	var hasMember bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_members WHERE group_id=$1 AND user_id=$2)`, groupID, p.SubjectID).Scan(&hasMember); err != nil || hasMember {
		return err
	}
	var historyFrom int64 = 1
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT history_from FROM fusion_group_collection_topics WHERE topic_id=$1),$2)`, topicID, committedSeq+1).Scan(&historyFrom); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO fusion_group_members(group_id,user_id,workspace_id,can_read,can_write,history_from) VALUES($1,$2,$3,true,true,$4)`, groupID, p.SubjectID, memberWS, historyFrom); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO fusion_group_member_history(topic_id,user_id,history_from) SELECT id,$2,$3 FROM fusion_group_topics WHERE group_id=$1 ON CONFLICT DO NOTHING`, groupID, p.SubjectID, historyFrom)
	return err
}

func (s *Service) UpdateGroupSettings(ctx context.Context, p iam.Principal, r GroupSettingsRequest) (Group, error) {
	if !valid(p) || p.IsService() || strings.TrimSpace(r.GroupChatID) == "" {
		return Group{}, ErrForbidden
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Group{}, err
	}
	defer rollback(ctx, tx)
	ownerID, nextBoundWS, nextShared, topicID, committedSeq, err := loadAndValidateGroupSettingsRow(ctx, tx, p, r)
	if err != nil {
		return Group{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE fusion_group_chats SET owner_id=$2,bound_workspace_id=$3,shared_sandbox_enabled=$4 WHERE id=$1`, r.GroupChatID, ownerID, nextBoundWS, nextShared); err != nil {
		return Group{}, err
	}
	if err = ensureGroupSettingsMember(ctx, tx, p, r.GroupChatID, topicID, nextBoundWS, committedSeq); err != nil {
		return Group{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Group{}, err
	}
	return s.Get(ctx, p, r.GroupChatID)
}

func loadAndValidateGroupSettingsRow(ctx context.Context, tx pgx.Tx, p iam.Principal, r GroupSettingsRequest) (string, string, bool, string, int64, error) {
	if err := requireLiveGroup(ctx, tx, r.GroupChatID); err != nil {
		return "", "", false, "", 0, err
	}
	var aliased bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_aliases WHERE alias_group_id=$1)`, r.GroupChatID).Scan(&aliased); err != nil {
		return "", "", false, "", 0, err
	}
	if aliased {
		return "", "", false, "", 0, ErrConflict
	}
	var ownerID, currentBoundWS, topicID string
	var currentShared bool
	var committedSeq int64
	err := tx.QueryRow(ctx, `SELECT g.owner_id,g.bound_workspace_id,g.shared_sandbox_enabled,g.topic_id,t.committed_seq FROM fusion_group_chats g JOIN fusion_group_topics t ON t.id=g.topic_id WHERE g.id=$1 FOR UPDATE OF g`, r.GroupChatID).Scan(&ownerID, &currentBoundWS, &currentShared, &topicID, &committedSeq)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, "", 0, ErrNotFound
	}
	if err != nil {
		return "", "", false, "", 0, err
	}
	nextBoundWS := currentBoundWS
	if r.BoundWorkspaceID != nil {
		nextBoundWS = strings.TrimSpace(*r.BoundWorkspaceID)
	}
	nextShared := currentShared
	if r.SharedSandboxEnabled != nil {
		nextShared = *r.SharedSandboxEnabled
	}
	ownerID, err = authorizeGroupSettingsMutation(p, ownerID, currentBoundWS, nextBoundWS)
	return ownerID, nextBoundWS, nextShared, topicID, committedSeq, err
}
