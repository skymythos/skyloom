// Package imgateway 定义同进程 IM 适配合同，不拥有平台身份或业务授权。
package imgateway

import "errors"

var (
	ErrInvalid       = errors.New("IM input is invalid")
	ErrNotFound      = errors.New("IM record not found")
	ErrForbidden     = errors.New("IM operation is forbidden")
	ErrConflict      = errors.New("IM record revision conflict")
	ErrUnavailable   = errors.New("IM provider is unavailable")
	ErrLeaseLost     = errors.New("IM delivery lease is lost")
	ErrThreadRebound = errors.New("IM target binding has changed")
	// ErrIdentityUnverified 表示角色 Bot 的外部身份尚未被实际读取并与冻结值核对
	// 一致（读取失败、为空、不匹配，或连接已停止）。此时既不能受理入站也不能发送。
	ErrIdentityUnverified = errors.New("IM Bot identity is not verified")
)

// ActionRejection 是可直接展示给操作者的回调拒绝，语义上等同 ErrInvalid。
// Message 只能是业务提示文案，不得包含原始错误、内部标识或凭据。
type ActionRejection struct{ Message string }

func (rejection *ActionRejection) Error() string { return rejection.Message }

func (rejection *ActionRejection) Is(target error) bool { return target == ErrInvalid }
