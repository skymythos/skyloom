package workspaceagent

import (
	"context"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type EmployeeAssignment struct {
	Source InstructionSource
	Root   bool
}

func (a *Application) resolveEmployeeAssignment(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (EmployeeAssignment, error) {
	if request.EmployeeID == "" {
		return EmployeeAssignment{}, nil
	}
	if request.ConversationType != ConversationTypeAgentSession || a.ResolveEmployeeAssignment == nil {
		return EmployeeAssignment{}, ErrCapabilityUnavailable
	}
	return a.ResolveEmployeeAssignment(ctx, principal, request.EmployeeID, request.WorkspaceID, request.ProjectID)
}

func matchesEmployeeAssignment(snapshot *InstructionSnapshot, employeeID string) bool {
	if snapshot != nil {
		for _, source := range snapshot.Sources {
			if source.Kind == "employee_assignment" {
				return source.ID == employeeID
			}
		}
	}
	return employeeID == ""
}
