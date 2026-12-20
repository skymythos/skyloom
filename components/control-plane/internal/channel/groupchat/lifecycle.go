package groupchat

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrDissolved = errors.Join(ErrForbidden, errors.New("groupchat.dissolved"))

func stableChannelGroupID(c Channel) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("fusion:group:"+channelIdentity(c))).String()
}

// 解散标记不依赖群内容表，清理后仍阻止迟到事件重新创建同一群。
const lifecycleSchema = `
CREATE TABLE IF NOT EXISTS fusion_group_dissolutions (
 group_id text PRIMARY KEY, confirmed_at timestamptz NOT NULL DEFAULT now(), purged_at timestamptz
);
ALTER TABLE fusion_group_dissolutions ADD COLUMN IF NOT EXISTS purged_at timestamptz;`

func requireLiveGroup(ctx context.Context, tx pgx.Tx, id string) error {
	var dissolved bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_dissolutions WHERE group_id=$1)`, id).Scan(&dissolved); err != nil {
		return err
	}
	if dissolved {
		return ErrDissolved
	}
	return nil
}

// ClaimAdministrator only initializes an empty administrator after current member authorization.
func (s *Service) ClaimAdministrator(ctx context.Context, p iam.Principal, id string) error {
	if p.IsService() {
		return ErrForbidden
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, id, true)
	if err != nil {
		return err
	}
	if g.OwnerID == "" {
		if _, err = tx.Exec(ctx, `UPDATE fusion_group_chats SET owner_id=$2,audience_revision=audience_revision+1 WHERE id=$1 AND owner_id=''`, id, p.SubjectID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// TransferAdministrator 将群管理权交给当前有写权限的真人成员，不改变资源归属或模型凭据。
func (s *Service) TransferAdministrator(ctx context.Context, from, to iam.Principal, id string) error {
	if !valid(to) || to.IsService() || to.SubjectID == from.SubjectID {
		return ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, from, id, true)
	if err != nil {
		return err
	}
	if g.OwnerID != from.SubjectID {
		return ErrForbidden
	}
	if _, err = s.authorized(ctx, tx, to, id, true); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_group_chats SET owner_id=$2,audience_revision=audience_revision+1 WHERE id=$1`, id, to.SubjectID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ConfirmChannelDissolved 只接受可信渠道的解散事件；移出 Bot 和暂时无权限不能调用此入口。
// 群行锁与消息写入共用，使解散后的新消息、执行和投递授权立即失效。
func (s *Service) ConfirmChannelDissolved(ctx context.Context, c Channel) (string, error) {
	if c.NamespaceID == "" || c.Provider == "" || c.InstallationID == "" || c.ExternalGroupID == "" {
		return "", ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer rollback(ctx, tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, channelIdentity(c)); err != nil {
		return "", err
	}
	id := stableChannelGroupID(c)
	var registered string
	err = tx.QueryRow(ctx, `SELECT g.id FROM fusion_group_channels c JOIN fusion_group_chats g ON g.id=c.group_id WHERE c.namespace_id=$1 AND c.provider=$2 AND c.installation_id=$3 AND c.external_group_id=$4 FOR UPDATE OF g`, c.NamespaceID, c.Provider, c.InstallationID, c.ExternalGroupID).Scan(&registered)
	if err == nil {
		id = registered
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1) ON CONFLICT DO NOTHING`, id); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

// RequireDissolved 只检查已确认的永久解散事实，不根据网络故障推测群状态。
func (s *Service) RequireDissolved(ctx context.Context, id string) error {
	var found bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_dissolutions WHERE group_id=$1)`, id).Scan(&found); err != nil {
		return err
	}
	if !found {
		return ErrForbidden
	}
	return nil
}
