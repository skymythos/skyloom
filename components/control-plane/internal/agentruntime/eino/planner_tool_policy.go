package eino

import (
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

type plannerToolPolicy struct {
	allowed    map[string]struct{}
	finalize   string
	noProgress int
}

// resolvePlannerToolPolicy intersects the server's opt-in allowlist with the
// already authorized tools before any model call. A policy name alone grants
// no authority and an invalid policy fails before tool side effects.
func resolvePlannerToolPolicy(request agentruntime.RuntimeRequest, tools map[string]agentruntime.RuntimeTool) (*plannerToolPolicy, error) {
	config := request.PlannerToolPolicy
	if config == nil {
		return nil, nil
	}
	if len(config.ToolNames) == 0 || config.FinalizeToolName == "" {
		return nil, ErrInvalidRequest
	}
	policy := &plannerToolPolicy{allowed: make(map[string]struct{}, len(config.ToolNames)), finalize: config.FinalizeToolName}
	for _, name := range config.ToolNames {
		if strings.TrimSpace(name) != name || name == "" {
			return nil, ErrInvalidRequest
		}
		if _, ok := tools[name]; !ok {
			return nil, ErrInvalidRequest
		}
		if _, duplicate := policy.allowed[name]; duplicate {
			return nil, ErrInvalidRequest
		}
		policy.allowed[name] = struct{}{}
	}
	if _, ok := policy.allowed[policy.finalize]; !ok {
		return nil, ErrInvalidRequest
	}
	return policy, nil
}

func (policy *plannerToolPolicy) recoverable(name string) bool {
	if policy == nil {
		return false
	}
	_, ok := policy.allowed[name]
	return ok
}

// validateBatchIdentity runs before the first side effect. Missing or reused
// call IDs have no unambiguous protocol response; finalize must be a separate
// model round so no candidate write can race its commit decision.
func (policy *plannerToolPolicy) validateBatchIdentity(calls []providerToolCall) error {
	if policy == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(calls))
	finalize := false
	for _, call := range calls {
		if strings.TrimSpace(call.id) == "" || strings.TrimSpace(call.name) == "" {
			return ErrInvalidRequest
		}
		if _, duplicate := seen[call.id]; duplicate {
			return ErrInvalidRequest
		}
		seen[call.id] = struct{}{}
		finalize = finalize || call.name == policy.finalize
	}
	if finalize && len(calls) != 1 {
		return ErrInvalidRequest
	}
	return nil
}

func (policy *plannerToolPolicy) diagnosticWithDetail(call providerToolCall, issue, fieldPath, reason string, size int) (json.RawMessage, error) {
	// 不同工具名或错误类型仍属于连续无有效修复，不能通过 A→B→A 重置计数。
	policy.noProgress++
	if policy.noProgress >= 2 {
		return nil, ErrToolNoProgress
	}
	if fieldPath == "" {
		fieldPath = "$"
	}
	return policy.marshalDiagnostic(agentruntime.PlannerToolDiagnostic{ToolName: call.name, CallID: call.id, RuleID: "tool_arguments." + issue, FieldPath: fieldPath, Reason: reason, ArgumentBytes: size})
}

func (policy *plannerToolPolicy) dependencyDiagnostic(call providerToolCall) (json.RawMessage, error) {
	return policy.marshalDiagnostic(agentruntime.PlannerToolDiagnostic{ToolName: call.name, CallID: call.id, RuleID: "dependency_not_applied", FieldPath: "$"})
}

func (policy *plannerToolPolicy) marshalDiagnostic(diagnostic agentruntime.PlannerToolDiagnostic) (json.RawMessage, error) {
	return json.Marshal(struct {
		Status      string                               `json:"status"`
		Diagnostics []agentruntime.PlannerToolDiagnostic `json:"diagnostics"`
	}{Status: "diagnostic", Diagnostics: []agentruntime.PlannerToolDiagnostic{diagnostic}})
}

func (policy *plannerToolPolicy) applied() {
	if policy != nil {
		policy.noProgress = 0
	}
}

func (policy *plannerToolPolicy) committed(name string, output json.RawMessage) (bool, error) {
	if policy == nil || name != policy.finalize {
		return false, nil
	}
	var outcome struct {
		Status            string `json:"status"`
		OperationID       string `json:"operationId"`
		CandidateRevision int64  `json:"candidateRevision"`
		ReceiptRef        string `json:"receiptRef"`
	}
	if json.Unmarshal(output, &outcome) != nil {
		return false, ErrToolInvocation
	}
	if outcome.Status != "committed" {
		return false, nil
	}
	if strings.TrimSpace(outcome.OperationID) == "" || outcome.CandidateRevision < 1 || strings.TrimSpace(outcome.ReceiptRef) == "" {
		return false, ErrToolInvocation
	}
	return true, nil
}
