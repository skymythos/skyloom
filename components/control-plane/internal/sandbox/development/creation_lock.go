package developmentenvironment

import "context"

type personalCreationCoordinator interface {
	withPersonalCreation(context.Context, string, func(context.Context) error) error
}

// withPersonalCreation 共用生命周期锁，重复创建等待前一个请求后返回 ErrLimit。
func (r *PostgresRepository) withPersonalCreation(ctx context.Context, userID string, create func(context.Context) error) error {
	return r.withLifecycleLock(ctx, userID, create, true)
}
