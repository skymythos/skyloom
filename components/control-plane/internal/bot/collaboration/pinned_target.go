package collaboration

import "context"

type pinnedTargetKey struct{}

// WithPinnedExecutionTarget 增加原目标约束，不授予权限。执行解析器仍须取得当前权威事实，
// 并与此值完全比较；不匹配时拒绝，不能用该上下文覆盖当前机器或环境事实。
func WithPinnedExecutionTarget(ctx context.Context, target ExecutionTarget) context.Context {
	return context.WithValue(ctx, pinnedTargetKey{}, target)
}
func PinnedExecutionTarget(ctx context.Context) (ExecutionTarget, bool) {
	t, ok := ctx.Value(pinnedTargetKey{}).(ExecutionTarget)
	return t, ok
}
