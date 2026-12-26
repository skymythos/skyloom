package groupchat

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// EnsureVerifiedChannel 只供验签、可信真人映射和 ChatAllowed 均通过的渠道入口调用。
// 可信 namespace/provider/chat 确定稳定共享群，安装只决定执行与投递；首次真人成为创建者，不使用 Bot owner。已撤销成员绝不自动重新授权。
// 新成员仅从其加入水位读取，不自动继承此前供应商历史。
func (s *Service) EnsureVerifiedChannel(ctx context.Context, p iam.Principal, channel Channel, workspaceID string) (Group, error) {
	if !valid(p) || p.IsService() || !p.CanAccessWorkspace(workspaceID) {
		return Group{}, ErrForbidden
	}
	if channel.Provider == "" || channel.InstallationID == "" || channel.ExternalGroupID == "" {
		return Group{}, ErrInvalid
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return Group{}, e
	}
	defer rollback(ctx, tx)
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, channelIdentity(channel)); e != nil {
		return Group{}, e
	}
	var id string
	e = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channels WHERE provider=$1 AND installation_id=$2 AND external_group_id=$3 AND (namespace_id=$4 OR namespace_id='')`, channel.Provider, channel.InstallationID, channel.ExternalGroupID, channel.NamespaceID).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) && channel.NamespaceID != "" {
		e = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channel_identities WHERE namespace_id=$1 AND provider=$2 AND external_group_id=$3`, channel.NamespaceID, channel.Provider, channel.ExternalGroupID).Scan(&id)
	}
	created := errors.Is(e, pgx.ErrNoRows)
	if e != nil && !created {
		return Group{}, e
	}
	if created {
		id = stableChannelGroupID(channel)
		if e = requireLiveGroup(ctx, tx, id); e != nil {
			return Group{}, e
		}
		_, initialName := channelGroupNames(channel)
		topic := uuid.NewSHA1(uuid.NameSpaceURL, []byte(id+":default")).String()
		_, e = tx.Exec(ctx, `INSERT INTO fusion_group_chats(id,topic_id,name,owner_id,create_key,create_digest) VALUES($1,$2,$3,$4,$5,$6)`, id, topic, initialName, p.SubjectID, "channel:"+channelIdentity(channel), channelIdentity(channel))
		if e != nil {
			return Group{}, e
		}
		_, e = tx.Exec(ctx, `INSERT INTO fusion_group_topics(id,group_id,external_thread_id,generation) VALUES($1,$2,'',$3)`, topic, id, uuid.NewString())
		if e != nil {
			return Group{}, e
		}
	}
	if e = upgradePlaceholderGroupName(ctx, tx, id, channel); e != nil {
		return Group{}, e
	}
	if e = registerChannel(ctx, tx, id, channel); e != nil {
		return Group{}, e
	}

	var next int64
	e = tx.QueryRow(ctx, `SELECT COALESCE(c.history_from,t.committed_seq+1) FROM fusion_group_chats g JOIN fusion_group_topics t ON t.id=g.topic_id LEFT JOIN fusion_group_collection_topics c ON c.topic_id=t.id WHERE g.id=$1 FOR UPDATE OF g`, id).Scan(&next)
	if e != nil {
		return Group{}, e
	}
	tag, e := tx.Exec(ctx, `INSERT INTO fusion_group_members(group_id,user_id,workspace_id,can_read,can_write,history_from) VALUES($1,$2,$3,true,true,$4) ON CONFLICT DO NOTHING`, id, p.SubjectID, workspaceID, next)
	if e != nil {
		return Group{}, e
	}
	if tag.RowsAffected() == 1 {
		_, e = tx.Exec(ctx, `INSERT INTO fusion_group_member_history(topic_id,user_id,history_from) SELECT t.id,$2,COALESCE(c.history_from,t.committed_seq+1) FROM fusion_group_topics t LEFT JOIN fusion_group_collection_topics c ON c.topic_id=t.id WHERE t.group_id=$1 ON CONFLICT DO NOTHING`, id, p.SubjectID)
		if e != nil {
			return Group{}, e
		}
	}
	if _, e = tx.Exec(ctx, `UPDATE fusion_group_chats SET owner_id=$2 WHERE id=$1 AND owner_id=''`, id, p.SubjectID); e != nil {
		return Group{}, e
	}
	if !created && tag.RowsAffected() == 1 {
		if _, e = tx.Exec(ctx, `UPDATE fusion_group_chats SET audience_revision=audience_revision+1 WHERE id=$1`, id); e != nil {
			return Group{}, e
		}
	}
	g, e := s.authorized(ctx, tx, p, id, false)
	if e != nil {
		return Group{}, e
	}
	return g, tx.Commit(ctx)
}
