package botgovernance

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type collectionRepository interface {
	CollectionAllowed(context.Context, string, string, string) (bool, error)
}

// CollectionAllowed 校验安装所在组织的群治理，不以某个群成员的 Fusion 账号作为收录身份。
// 收录不选择执行 Workspace；任务发起时仍逐个校验本人可用 Workspace。
func (s *Service) CollectionAllowed(ctx context.Context, organization, provider, chat string) (bool, error) {
	if s == nil {
		return false, ErrUnavailable
	}
	if organization == "" || !imgateway.SupportsGroupCollection(provider) || chat == "" {
		return false, ErrInvalid
	}
	repo, ok := s.repository.(collectionRepository)
	if !ok {
		return false, ErrUnavailable
	}
	return repo.CollectionAllowed(ctx, organization, provider, chat)
}

func (r *PostgresRepository) CollectionAllowed(ctx context.Context, organization, provider, chat string) (bool, error) {
	var allowed bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces w LEFT JOIN bot_workspace_policies p ON p.workspace_id=w.id WHERE w.organization_id=$1 AND w.status='active' AND (NOT COALESCE(p.enforce_chat_allowlist,false) OR EXISTS(SELECT 1 FROM bot_chat_allowlist a WHERE a.workspace_id=w.id AND a.provider=$2 AND a.external_chat_id=$3)))`, organization, provider, chat).Scan(&allowed)
	return allowed, err
}
