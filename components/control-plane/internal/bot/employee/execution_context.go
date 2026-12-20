package employee

import "context"

// ExecutionIdentity 由可信会话/member准入写入；浏览器不能自行选择owner或注入他人员工记忆。
type ExecutionIdentity struct {
	OwnerUserID string
	EmployeeID  string
	ExecutionScope
	EmployeeRevision uint64
}
type executionIdentityKey struct{}

func ExecutionIdentityFromContext(ctx context.Context) (ExecutionIdentity, bool) {
	v, ok := ctx.Value(executionIdentityKey{}).(ExecutionIdentity)
	return v, ok
}
