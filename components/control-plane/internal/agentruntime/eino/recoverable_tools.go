package eino

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

var assistantRecoverableToolNames = map[string]struct{}{
	"employee_capability_search__v1": {},
	"employee_capability_get__v1":    {},
	"prepare_employee_create__v1":    {},
	"prepare_resource_create__v1":    {},
}

type assistantRecoveryState struct {
	noProgress int
}

func (s *assistantRecoveryState) recoverable(name string) bool {
	if s == nil {
		return false
	}
	_, ok := assistantRecoverableToolNames[name]
	return ok
}

func (s *assistantRecoveryState) diagnostic(call providerToolCall, issue string, size int) (json.RawMessage, error) {
	s.noProgress++
	if s.noProgress >= 3 {
		return nil, ErrToolNoProgress
	}
	return json.Marshal(struct {
		Status      string                               `json:"status"`
		Diagnostics []agentruntime.PlannerToolDiagnostic `json:"diagnostics"`
	}{
		Status: "diagnostic",
		Diagnostics: []agentruntime.PlannerToolDiagnostic{{
			ToolName:      call.name,
			CallID:        call.id,
			RuleID:        "tool_arguments." + issue,
			FieldPath:     "$",
			ArgumentBytes: size,
		}},
	})
}

func (s *assistantRecoveryState) reset() {
	if s != nil {
		s.noProgress = 0
	}
}

func tryRecoverToolArgumentFailure(
	plannerPolicy *plannerToolPolicy,
	recovery *assistantRecoveryState,
	call providerToolCall,
	issue string,
	size int,
	request agentruntime.RuntimeRequest,
	ctx context.Context,
) (json.RawMessage, bool, error) {
	if plannerPolicy.recoverable(call.name) && issue != "too_large" {
		diagnostic, err := plannerPolicy.diagnostic(call, issue, size)
		if err != nil {
			return nil, true, err
		}
		observePlannerDiagnostic(request, ctx, call, diagnostic)
		return diagnostic, true, nil
	}
	if recovery.recoverable(call.name) && issue != "too_large" {
		diagnostic, err := recovery.diagnostic(call, issue, size)
		if err != nil {
			return nil, true, err
		}
		observePlannerDiagnostic(request, ctx, call, diagnostic)
		return diagnostic, true, nil
	}
	return nil, false, nil
}

func recoverBindError(
	plannerPolicy *plannerToolPolicy,
	recovery *assistantRecoveryState,
	call providerToolCall,
	bindErr error,
	size int,
	request agentruntime.RuntimeRequest,
	ctx context.Context,
) (json.RawMessage, bool, error) {
	if !errors.Is(bindErr, agentruntime.ErrInvalidRuntimeTool) {
		return nil, false, nil
	}
	return tryRecoverToolArgumentFailure(plannerPolicy, recovery, call, "schema_mismatch", size, request, ctx)
}
