package trackerconnector_test

import (
	"errors"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"strings"
	"testing"
)

// FinishAuthorizationCallback 供公共 callback 使用：connector 从一次性 state
// 事务解析，成功时交换 token 并返回完成信息与发起页。
func TestFinishAuthorizationCallbackResolvesConnectorFromState(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "/back")
	result, err := registry.FinishAuthorizationCallback(t.Context(), state, "code-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.ConnectorID != "jira-acme" || result.ReturnTo != "/back" || result.Completion.CloudID != "cloud-1" ||
		result.Completion.AccountID != "account-42" || len(result.Completion.Scopes) != 2 || result.Completion.ExpiresAt.IsZero() {
		t.Fatalf("callback result = %#v", result)
	}
	// state 一次性消费：同一 state 重放必须失败，不能覆盖已保存的授权。
	if _, err = registry.FinishAuthorizationCallback(t.Context(), state, "code-2"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("replayed state error = %v", err)
	}
}

// 用户在同意页取消（code 为空）时也消费事务并返回发起页，供 HTTP 层安全回跳。
func TestFinishAuthorizationCallbackConsumesStateOnDenial(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "/connectors/jira")
	result, err := registry.FinishAuthorizationCallback(t.Context(), state, "")
	if !errors.Is(err, trackerconnector.ErrAuthorizationDenied) || result.ConnectorID != "jira-acme" || result.ReturnTo != "/connectors/jira" {
		t.Fatalf("denied callback = %#v, %v", result, err)
	}
	if _, err = registry.FinishAuthorizationCallback(t.Context(), state, ""); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("replayed denied state error = %v", err)
	}
}

// 未知/格式非法的 state 返回空结果与 ErrInvalid：HTTP 层因此只能回答中立 401，
// 没有可回跳的 returnTo，也不会泄露事务信息。
func TestFinishAuthorizationCallbackRejectsUnknownState(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	for _, state := range []string{"", "short", strings.Repeat("s", 32)} {
		result, err := registry.FinishAuthorizationCallback(t.Context(), state, "code-1")
		if !errors.Is(err, trackerconnector.ErrInvalid) || result.ConnectorID != "" || result.ReturnTo != "" {
			t.Fatalf("state %q result = %#v, err = %v", state, result, err)
		}
	}
}
