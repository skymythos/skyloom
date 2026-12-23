package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 群内可读、可发不等于角色可用；目录每次重验本人固定角色的当前权限。
func groupChatRoleUse(employees *employee.Service) func(context.Context, iam.Principal, string) error {
	return func(ctx context.Context, p iam.Principal, id string) error {
		v, err := employees.Get(ctx, p, id, employee.ExecutionScope{})
		if err != nil {
			return err
		}
		if v.Lifecycle != employee.Active {
			return employee.ErrForbidden
		}
		return nil
	}
}
