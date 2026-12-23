package customconnector

import (
	"context"
	"time"
)

const refreshClaimTimeout = 30 * time.Second

func (r *PostgresRepository) ClaimRefresh(ctx context.Context, expected authorizationRecord, _ time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE custom_connector.user_authorizations SET refresh_started_at=clock_timestamp() WHERE owner_user_id=$1 AND workspace_id=$2 AND connector_id=$3 AND revision=$4 AND configured=true AND refresh_started_at IS NULL`, expected.OwnerUserID, expected.WorkspaceID, expected.ConnectorID, expected.Revision)
	return tag.RowsAffected() == 1, err
}

// claimRefresh 让同一授权只有一个续期请求；失联 claim 不重放可能已消费的轮换 RT。
func (s *service) claimRefresh(ctx context.Context, authorization authorizationRecord) error {
	claimed, err := s.repository.ClaimRefresh(ctx, authorization, s.now())
	if err != nil {
		return err
	}
	if claimed {
		return nil
	}
	current, err := s.repository.GetAuthorization(ctx, authorization.OwnerUserID, authorization.WorkspaceID, authorization.ConnectorID)
	if err != nil {
		return err
	}
	if !current.Configured {
		return ErrAuthorization
	}
	now := current.ObservedAt
	if now.IsZero() {
		now = s.now()
	}
	if current.RefreshStartedAt != nil && !now.Before(current.RefreshStartedAt.Add(refreshClaimTimeout)) {
		s.abortRefresh(ctx, current)
		return ErrAuthorization
	}
	return ErrProvider
}

// abortRefresh 的 CAS 不会覆盖并发重授权/撤权；清理失败时保留 claim，由过期检查拒绝旧 RT。
func (s *service) abortRefresh(ctx context.Context, authorization authorizationRecord) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.repository.RevokeAuthorization(cleanup, authorization.OwnerUserID, authorization.WorkspaceID, authorization.ConnectorID, authorization.Revision, s.now())
}
