package sandboxdiagnostics

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func (s *Service) resolveAutomation(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
	if s.Automation == nil {
		return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrCapabilityUnavailable
	}
	run, err := s.Automation.AuthorizeDiagnosticRun(ctx, p, target.WorkspaceID, target.ID)
	if err != nil {
		return target, diagnostics.Endpoint{}, nil, err
	}
	target, _ = SelectAutomationDiagnosticTarget(run, target)
	evidence := automationDiagnosticEvidence(run, target)
	evidence = append(evidence, s.AutomationSavedTrace(ctx, p, target)...)
	return target, diagnostics.Endpoint{}, evidence, nil
}

func SelectAutomationDiagnosticTarget(run automation.Run, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, bool) {
	if target.Generation == 0 {
		target.Generation = run.RuntimeGeneration
	}
	if target.ExecutionGeneration == 0 {
		value, err := strconv.Atoi(strconv.FormatUint(run.ExecutionGeneration, 10))
		if err != nil {
			return target, false
		}
		target.ExecutionGeneration = value
	}
	if target.Generation != run.RuntimeGeneration || !GenerationMatches(target.ExecutionGeneration, run.ExecutionGeneration) {
		return target, false
	}
	return selectAutomationDiagnosticNode(run.Nodes, target)
}

func selectAutomationDiagnosticNode(nodes []automation.NodeResult, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, bool) {
	for _, node := range nodes {
		if target.NodeID != node.ID && (target.NodeID != "" || len(nodes) != 1) {
			continue
		}
		target.NodeID = node.ID
		if target.AttemptID == "" {
			target.AttemptID = node.AttemptID
		}
		return target, target.AttemptID != "" && target.AttemptID == node.AttemptID && node.Status == "running"
	}
	return target, false
}

func GenerationMatches(requested int, actual uint64) bool {
	return strconv.Itoa(requested) == strconv.FormatUint(actual, 10)
}

func automationDiagnosticEvidence(run automation.Run, target sandboxdiagnostic.Target) []sandboxdiagnostic.Evidence {
	evidence := []sandboxdiagnostic.Evidence{{Source: "persisted_automation_state", Text: fmt.Sprintf("Run status: %s; current runtime generation: %d; current execution generation: %d", run.Status, run.RuntimeGeneration, run.ExecutionGeneration)}}
	if run.RuntimeGeneration != target.Generation {
		return evidence
	}
	for _, node := range run.Nodes {
		if node.ID != target.NodeID {
			continue
		}
		if node.AttemptID == target.AttemptID && GenerationMatches(target.ExecutionGeneration, node.Generation) {
			text, _ := json.Marshal(map[string]any{"nodeId": node.ID, "attemptId": node.AttemptID, "generation": node.Generation, "status": node.Status, "failure": node.Error})
			evidence = append(evidence, sandboxdiagnostic.Evidence{Source: "persisted_automation_attempt", Text: string(text)})
		}
		for _, attempt := range node.Attempts {
			if attempt.ID == target.AttemptID && GenerationMatches(target.ExecutionGeneration, attempt.Generation) {
				text, _ := json.Marshal(map[string]any{"nodeId": node.ID, "attemptId": attempt.ID, "generation": attempt.Generation, "status": attempt.Status, "failure": attempt.Error})
				evidence = append(evidence, sandboxdiagnostic.Evidence{Source: "persisted_automation_attempt_history", Text: string(text)})
			}
		}
	}
	return evidence
}

func (s *Service) AutomationSavedTrace(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) []sandboxdiagnostic.Evidence {
	if target.NodeID == "" || target.AttemptID == "" {
		return nil
	}
	evidence := s.automationJournalEvidence(ctx, target)
	page, err := s.Automation.ListToolCalls(ctx, p, target.WorkspaceID, target.ID, target.NodeID, target.AttemptID, "")
	if err != nil {
		return evidence
	}
	for _, call := range page.Items {
		if call.RuntimeGeneration != target.Generation || !GenerationMatches(target.ExecutionGeneration, call.Generation) {
			continue
		}
		text, _ := json.Marshal(map[string]any{"nodeId": call.NodeID, "attemptId": call.AttemptID, "tool": call.Name, "status": call.Status, "runtimeGeneration": call.RuntimeGeneration, "generation": call.Generation})
		evidence = append(evidence, sandboxdiagnostic.Evidence{Source: "persisted_automation_tool_trace", Text: string(text)})
		if len(evidence) >= 20 {
			break
		}
	}
	return evidence
}

func (s *Service) automationJournalEvidence(ctx context.Context, target sandboxdiagnostic.Target) []sandboxdiagnostic.Evidence {
	if s.Automation.Journals == nil {
		return nil
	}
	journal, err := s.Automation.Journals.GetJournal(ctx, target.WorkspaceID, target.ID)
	if err != nil || journal.Run.RunID != target.ID || journal.Run.WorkspaceID != target.WorkspaceID {
		return nil
	}
	if journal.Run.RuntimeGeneration != target.Generation || !GenerationMatches(target.ExecutionGeneration, journal.Run.ExecutionGeneration) {
		return nil
	}
	for _, attempt := range journal.Run.Attempts {
		if attempt.NodeID == target.NodeID && attempt.ID == target.AttemptID {
			text, _ := json.Marshal(map[string]any{"nodeId": attempt.NodeID, "attemptId": attempt.ID, "status": attempt.Status, "failure": attempt.Error, "sequence": journal.Run.Sequence, "runtimeGeneration": journal.Run.RuntimeGeneration})
			return []sandboxdiagnostic.Evidence{{Source: "persisted_automation_journal", Text: string(text)}}
		}
	}
	return nil
}
