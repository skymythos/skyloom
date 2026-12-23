package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// 恢复类别只能来自 Go 身份；同名错误、未知受理或网络失败不能变成“可重试”。
func TestRuntimeToolRecoveryRetainsOnlyFixedErrorIdentity(t *testing.T) {
	for _, want := range []error{
		ErrRuntimeToolStateChanged, ErrRuntimeToolResourceNotFound, ErrRuntimeToolManagedWorkRequiresDispatch,
		ErrRuntimeToolInvalidArguments, ErrRuntimeToolCollaborationTargetNotMember, ErrRuntimeToolCollaborationMembershipInactive,
		ErrRuntimeToolCollaborationRootInactive, ErrRuntimeToolCollaborationUnauthorized, ErrRuntimeToolCollaborationLimitReached,
		ErrRuntimeToolMemberNotReady, ErrRuntimeToolDependencyUnavailable,
		ErrRuntimeToolLocalConnectorUnavailable, ErrRuntimeToolLocalConnectorRejected,
	} {
		t.Run(want.Error(), func(t *testing.T) {
			wrapped := fmt.Errorf("private-token dependency arguments: %w", want)
			got := executeRecoveryFixture(t, wrapped)
			if !errors.Is(got, want) || errors.Is(got, ErrPlatformOperationRejected) || strings.Contains(got.Error(), "private-token") {
				t.Fatalf("error identity or redaction changed: %v", got)
			}
			next, _ := RuntimeToolRecovery(got)
			if next == "" || !strings.Contains(next, "先") {
				t.Fatalf("missing read-before-action guidance: %q", next)
			}
		})
	}
	for _, text := range []string{"tool_state_changed", "tool_resource_not_found", "tool_managed_work_requires_dispatch", "platform_operation_rejected", "admission_unknown private-token"} {
		t.Run(text, func(t *testing.T) {
			got := executeRecoveryFixture(t, errors.New(text))
			if !errors.Is(got, ErrRuntimeToolInvocation) {
				t.Fatalf("untrusted text acquired recovery or terminal identity: %v", got)
			}
		})
	}
}

func executeRecoveryFixture(t *testing.T, failure error) error {
	t.Helper()
	tools, err := NewRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Name: "recover", Version: "v1", Description: "Recovery fixture",
		InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
		Timeout: time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(context.Context, RuntimeToolCall) (json.RawMessage, error) {
		return nil, failure
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = tools[0].Execute(t.Context(), RuntimeToolCall{Name: "recover__v1", WorkspaceID: "workspace", Arguments: json.RawMessage(`{}`)})
	return err
}
