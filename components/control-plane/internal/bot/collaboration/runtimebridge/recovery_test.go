package runtimebridge

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

// 协作工具失败只保留固定类别；包装中的依赖文本和原始参数不能借错误消息出站。
func TestRuntimeToolFailureMapsOnlyFixedCollaborationIdentities(t *testing.T) {
	cases := []struct {
		failure error
		want    error
	}{
		{collaborationrun.ErrTargetNotInRoot, agentruntime.ErrRuntimeToolCollaborationTargetNotMember},
		{collaborationrun.ErrMembershipNotActive, agentruntime.ErrRuntimeToolCollaborationMembershipInactive},
		{collaborationrun.ErrRootNotActive, agentruntime.ErrRuntimeToolCollaborationRootInactive},
		{collaborationrun.ErrDeadlineExceeded, agentruntime.ErrRuntimeToolCollaborationRootInactive},
		{collaborationrun.ErrAdmissionBlocked, agentruntime.ErrRuntimeToolCollaborationRootInactive},
		{collaborationrun.ErrNotCoordinator, agentruntime.ErrRuntimeToolCollaborationUnauthorized},
		{collaborationrun.ErrSelfDelegation, agentruntime.ErrRuntimeToolCollaborationUnauthorized},
		{collaborationrun.ErrDepthExceeded, agentruntime.ErrRuntimeToolCollaborationUnauthorized},
		{collaborationrun.ErrForbidden, agentruntime.ErrRuntimeToolCollaborationUnauthorized},
		{collaboration.ErrForbidden, agentruntime.ErrRuntimeToolCollaborationUnauthorized},
		{collaborationrun.ErrConcurrencyLimit, agentruntime.ErrRuntimeToolCollaborationLimitReached},
		{collaborationrun.ErrTokenBudget, agentruntime.ErrRuntimeToolCollaborationLimitReached},
		{collaborationrun.ErrReworkLimit, agentruntime.ErrRuntimeToolCollaborationLimitReached},
		{collaborationrun.ErrConflict, agentruntime.ErrRuntimeToolStateChanged},
		{collaborationrun.ErrIdempotencyConflict, agentruntime.ErrRuntimeToolStateChanged},
		{collaborationrun.ErrTargetMismatch, agentruntime.ErrRuntimeToolStateChanged},
		{collaborationrun.ErrExecutionUnverifiable, agentruntime.ErrRuntimeToolStateChanged},
		{collaborationrun.ErrNotFound, agentruntime.ErrRuntimeToolResourceNotFound},
		{collaboration.ErrNotFound, agentruntime.ErrRuntimeToolResourceNotFound},
		{collaborationrun.ErrInvalid, agentruntime.ErrRuntimeToolInvalidArguments},
		{collaboration.ErrInvalid, agentruntime.ErrRuntimeToolInvalidArguments},
		{employee.ErrNotReady, agentruntime.ErrRuntimeToolMemberNotReady},
		{collaboration.ErrPersonalCredentialRequired, agentruntime.ErrRuntimeToolMemberNotReady},
		{collaborationrun.ErrAuthorityDependency, agentruntime.ErrRuntimeToolDependencyUnavailable},
		{collaborationrun.ErrTargetUnavailable, agentruntime.ErrRuntimeToolDependencyUnavailable},
		{collaborationrun.ErrEnforcementUnavailable, agentruntime.ErrRuntimeToolDependencyUnavailable},
		{collaboration.ErrAgentUnavailable, agentruntime.ErrRuntimeToolDependencyUnavailable},
		{collaboration.ErrExecutionUnavailable, agentruntime.ErrRuntimeToolDependencyUnavailable},
		{collaboration.ErrMemoryUnavailable, agentruntime.ErrRuntimeToolDependencyUnavailable},
	}
	for _, test := range cases {
		t.Run(test.want.Error()+"/"+test.failure.Error(), func(t *testing.T) {
			got := RuntimeToolFailure(fmt.Errorf("private-token dependency: %w", test.failure))
			if !errors.Is(got, test.want) || strings.Contains(got.Error(), "private-token") {
				t.Fatalf("mapped failure = %v, want %v", got, test.want)
			}
			if next, identity := agentruntime.RuntimeToolRecovery(got); !errors.Is(identity, test.want) || next == "" {
				t.Fatalf("recovery = %q %v", next, identity)
			}
		})
	}
}

func TestRuntimeToolFailureLeavesUnknownTextGeneric(t *testing.T) {
	if got := RuntimeToolFailure(nil); got != nil {
		t.Fatalf("nil failure changed: %v", got)
	}
	for _, failure := range []error{
		errors.New("tool_state_changed"),
		errors.New("private-token unknown"),
	} {
		if got := RuntimeToolFailure(failure); !errors.Is(got, failure) {
			t.Fatalf("unknown failure changed: %v", got)
		}
	}
}
