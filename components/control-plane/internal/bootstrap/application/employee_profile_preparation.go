package application

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
)

// employeeProfilePreparer 从员工配置准备执行快照，连接沿用本人当前授权。
type employeeProfilePreparer struct {
	current   func() *roleAutoRuntime
	readiness employeeReadinessResolver
}

func (a employeeProfilePreparer) PrepareExecution(ctx context.Context, p identity.Principal, value employee.Instance, scope employee.ExecutionScope) (employee.Readiness, error) {
	if err := validateEmployeeProfileOwner(p, value, scope); err != nil {
		return employee.Readiness{}, err
	}
	auto, err := a.runtime()
	if err != nil {
		return employee.Readiness{}, err
	}
	query := collaborationrun.ProfileQuery{EmployeeID: value.EmployeeID, OwnerUserID: p.SubjectID, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, AgentID: value.EmployeeID}
	existing, err := auto.repo.ResolveRoleProfile(ctx, query)
	if err != nil {
		return employee.Readiness{}, err
	}
	if existing.Status == "ready" && existing.Profile.ReleaseID == value.ExecutionReference().ReleaseID {
		return a.readiness.CheckReadiness(ctx, p, value, scope)
	}
	command := roleimhttp.RoleProfileCommand{EmployeeID: value.EmployeeID, WorkspaceID: scope.WorkspaceID, ProjectID: existing.Profile.ProjectID, AgentID: value.EmployeeID, ReleaseID: value.ExecutionReference().ReleaseID, ConnectionRef: existing.Profile.ConnectionRef, ExpectedRevision: existing.Profile.Revision}
	for _, ref := range value.Configuration.Capabilities {
		command.Selections = append(command.Selections, roleimhttp.RoleProfileSelection{Kind: ref.Kind, Name: ref.Name})
	}
	if _, err = auto.ConfigureRoleProfile(ctx, p, command); err != nil {
		return a.recoverProfile(ctx, p, value, scope, query, err)
	}
	return a.readiness.CheckReadiness(ctx, p, value, scope)
}

func (a employeeProfilePreparer) recoverProfile(ctx context.Context, p identity.Principal, value employee.Instance, scope employee.ExecutionScope, query collaborationrun.ProfileQuery, cause error) (employee.Readiness, error) {
	if errors.Is(cause, collaborationrun.ErrIdempotencyConflict) || errors.Is(cause, collaborationrun.ErrConflict) {
		winning, err := a.current().repo.ResolveRoleProfile(ctx, query)
		if err != nil {
			return employee.Readiness{}, err
		}
		if winning.Status == "ready" && winning.Profile.ReleaseID == value.ExecutionReference().ReleaseID {
			return a.readiness.CheckReadiness(ctx, p, value, scope)
		}
	}
	if errors.Is(cause, collaborationrun.ErrForbidden) {
		return employee.Readiness{State: employee.Blocked, Reasons: []string{"connector_unauthorized"}}, nil
	}
	return employee.Readiness{}, cause
}

func validateEmployeeProfileOwner(p identity.Principal, value employee.Instance, scope employee.ExecutionScope) error {
	if p.SubjectID == "" || value.OwnerUserID != p.SubjectID || !p.CanAccessWorkspace(scope.WorkspaceID) {
		return employee.ErrForbidden
	}
	if value.Kind != employee.Professional || value.Lifecycle != employee.Active || value.Configuration == nil {
		return employee.ErrNotReady
	}
	return nil
}

func (a employeeProfilePreparer) runtime() (*roleAutoRuntime, error) {
	if a.current == nil || a.current() == nil {
		return nil, employee.ErrUnavailable
	}
	auto := a.current()
	if auto.repo == nil || auto.service == nil {
		return nil, employee.ErrUnavailable
	}
	return auto, nil
}
