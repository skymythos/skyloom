package planningasset

import "errors"

var (
	errToolOutputInvalid  = errors.New("invalid planning asset tool output")
	errToolOutputTooLarge = errors.New("planning asset tool output too large")
)

// runtimeToolFailure 保留内部原因链供分类，只向 Planner 提供稳定原因码。
// 对外 Error 不返回数据库、凭据或资产正文；errors.Is 仍可检查原领域错误。
type runtimeToolFailure struct{ cause error }

func (failure runtimeToolFailure) Error() string {
	return "planning asset tool failed: " + failure.PlanningFailureReason()
}
func (failure runtimeToolFailure) Unwrap() error { return failure.cause }
func (failure runtimeToolFailure) PlanningFailureReason() string {
	switch {
	case errors.Is(failure.cause, errToolOutputInvalid):
		return "invalid_tool_output"
	case errors.Is(failure.cause, errToolOutputTooLarge):
		return "tool_output_too_large"
	case errors.Is(failure.cause, ErrInvalidToolCall):
		return "invalid_tool_arguments"
	case errors.Is(failure.cause, ErrInvalidRequest):
		return "invalid_asset_reference"
	case errors.Is(failure.cause, ErrNotFound):
		return "asset_not_found"
	case errors.Is(failure.cause, ErrDigestChanged):
		return "asset_digest_changed"
	case errors.Is(failure.cause, ErrForbidden):
		return "asset_access_denied"
	default:
		return "asset_read_failed"
	}
}
