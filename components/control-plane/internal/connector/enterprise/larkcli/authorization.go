package larkcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"time"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

const authorizationNotificationLimit = 32 << 10

// authorizationNotifications 按当前租约去重，只有持久回调成功才记录；失败允许原请求重试。
// 信号量等待和回调共用预算，避免并发通知阻塞整轮 CLI。
type authorizationNotifications struct {
	gate      chan struct{}
	delivered map[string]bool
}

func (r *Resolver) authorizationRequired(ctx context.Context, p enterprise.Principal, scope Scope, authorize func(context.Context) error, id string, w http.ResponseWriter, req *http.Request, notifications *authorizationNotifications) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	stopBody := context.AfterFunc(ctx, func() { _ = req.Body.Close() })
	defer stopBody()
	if err := authorize(ctx); err != nil {
		writeError(w, err)
		return
	}
	notification, err := decodeAuthorizationRequired(w, req)
	if err != nil {
		http.Error(w, "invalid authorization notification", http.StatusBadRequest)
		return
	}
	notification, err = r.authorizeNotification(ctx, p, scope, authorize, id, notification)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := notifications.notify(ctx, scope.OnAuthorizationRequired, notification); err != nil {
		http.Error(w, "authorization notification could not be recorded", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// authorizeNotification 核对当前连接归属，不要求令牌可用，也不触发续期。
func (r *Resolver) authorizeNotification(ctx context.Context, p enterprise.Principal, scope Scope, authorize func(context.Context) error, id string, notification clibroker.AuthorizationRequired) (clibroker.AuthorizationRequired, error) {
	rows, err := r.Connector.ListLarkCLIConnections(ctx, p, scope.WorkspaceID)
	if err != nil {
		return clibroker.AuthorizationRequired{}, err
	}
	for _, row := range rows {
		if row.ID != id || !row.Active || scope.Shared && (row.Provider != scope.ProviderID || row.ExternalTenantID != scope.ExternalTenantID) {
			continue
		}
		notification.WorkspaceID, notification.ConnectionID, notification.Provider = scope.WorkspaceID, id, row.Provider
		notification.ConnectorKind, notification.ConnectorID = "lark", id
		if err := authorize(ctx); err != nil {
			return clibroker.AuthorizationRequired{}, err
		}
		if notification.Valid() {
			return notification, nil
		}
	}
	return clibroker.AuthorizationRequired{}, enterprise.ErrForbidden
}

// reportCredentialAuthorization 把受信凭据层的重新授权要求写入同一事件通道。
// 普通网络失败、业务拒绝和资源权限不足不产生授权操作。
func (r *Resolver) reportCredentialAuthorization(ctx context.Context, p enterprise.Principal, scope Scope, authorize func(context.Context) error, id string, failure error, notifications *authorizationNotifications) error {
	if !errors.Is(failure, enterprise.ErrAuthorization) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	notification, err := r.authorizeNotification(ctx, p, scope, authorize, id, clibroker.AuthorizationRequired{Reason: "authorization_required"})
	if err != nil {
		return err
	}
	return notifications.notify(ctx, scope.OnAuthorizationRequired, notification)
}

func decodeAuthorizationRequired(w http.ResponseWriter, req *http.Request) (clibroker.AuthorizationRequired, error) {
	var value clibroker.AuthorizationRequired
	mediaType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || req.URL.RawQuery != "" {
		return value, enterprise.ErrInvalid
	}
	body := http.MaxBytesReader(w, req.Body, authorizationNotificationLimit)
	defer func() { _ = body.Close() }()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, err
	}
	if decoder.Decode(new(any)) != io.EOF || value.WorkspaceID != "" || value.ConnectionID != "" || value.Provider != "" ||
		value.ConnectorKind != "" || value.ConnectorID != "" || value.WaitID != "" || value.WaitState != "" {
		return value, enterprise.ErrInvalid
	}
	check := value
	check.WorkspaceID = "validation"
	if !check.Valid() {
		return value, enterprise.ErrInvalid
	}
	return value, nil
}

func (n *authorizationNotifications) notify(ctx context.Context, report func(context.Context, clibroker.AuthorizationRequired) error, value clibroker.AuthorizationRequired) error {
	if report == nil {
		return nil
	}
	select {
	case n.gate <- struct{}{}:
		defer func() { <-n.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	slices.Sort(value.MissingScopes)
	key, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if n.delivered[string(key)] {
		return nil
	}
	if len(n.delivered) >= 128 {
		return errors.New("authorization notification limit reached")
	}
	if err := report(ctx, value); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	n.delivered[string(key)] = true
	return nil
}
