package trackerconnector

import (
	"context"
	"errors"
)

// ErrAuthorizationDenied 表示用户在 Atlassian 同意页取消授权，或 provider 通过
// error 参数回传失败。一次性事务已被消费，HTTP 层应把浏览器送回发起页，而不是
// 让用户重试同一个 callback。
var ErrAuthorizationDenied = errors.New("tracker authorization was denied")

// OAuthCallbackResult 是公共 OAuth callback 的处理结果：ConnectorID 与 ReturnTo
// 来自一次性事务（state 有效时总是可用），Completion 只在成功时有值且不含 token。
type OAuthCallbackResult struct {
	ConnectorID string
	ReturnTo    string
	Completion  AuthorizationCompletion
}

// FinishAuthorizationCallback 完成公共 OAuth callback，供没有登录会话的浏览器
// 跳转使用。它和 CompleteAuthorization 的区别：
//   - connector 从一次性 state 事务读取：Atlassian 只回传 state/code，没有
//     connector 上下文，而事务里已经绑定了 connector、用户与工作区；
//   - code 为空（用户取消或 provider 回传 error）时也消费事务，并返回事务里的
//     returnTo，让 HTTP 层安全地把浏览器送回发起页。
//
// 输入：state 是 Atlassian 回传的原值（只用于计算哈希）；code 是授权码，取消时为空。
// 输出：state 有效时总是返回 ConnectorID/ReturnTo；成功时 Completion 带 cloud id、
// account id、scopes 与过期时间（不含任何 token）。
// 失败：state 缺失/未知/已消费/过期 ErrInvalid；用户取消 ErrAuthorizationDenied；
// token 交换或站点查询被拒 ErrRemoteUnauthorized；远端故障 ErrRemoteUnavailable；
// 并发重新授权 ErrRevisionConflict；OAuth app 配置缺失 ErrUnavailable。
// 副作用：一次性消费 state；成功时保存加密授权。
func (r *Registry) FinishAuthorizationCallback(ctx context.Context, state, code string) (OAuthCallbackResult, error) {
	if !validOAuthState(state) {
		return OAuthCallbackResult{}, ErrInvalid
	}
	transaction, err := r.repository.TakeOAuthTransaction(ctx, hashOAuthState(state))
	if errors.Is(err, ErrNotFound) {
		return OAuthCallbackResult{}, ErrInvalid
	}
	if err != nil {
		return OAuthCallbackResult{}, err
	}
	result := OAuthCallbackResult{ConnectorID: transaction.ConnectorID, ReturnTo: transaction.ReturnTo}
	if r.now().UTC().After(transaction.ExpiresAt) {
		return result, ErrInvalid
	}
	if code == "" {
		return result, ErrAuthorizationDenied
	}
	if !validOAuthCode(code) {
		return result, ErrInvalid
	}
	grant, err := r.completeOAuthExchange(ctx, transaction, code)
	if err != nil {
		return result, err
	}
	result.Completion = AuthorizationCompletion{
		UserID:      grant.UserID,
		WorkspaceID: grant.WorkspaceID,
		Revision:    grant.Revision,
		CloudID:     grant.CloudID,
		AccountID:   grant.AccountID,
		ReturnTo:    transaction.ReturnTo,
		Scopes:      oauthScopes(grant.Scopes),
		ExpiresAt:   grant.ExpiresAt,
	}
	return result, nil
}
