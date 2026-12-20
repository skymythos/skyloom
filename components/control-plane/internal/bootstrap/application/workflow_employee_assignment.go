package application

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
)

func (a *employeeWorkNodeResolver) validateAssignment(ctx context.Context, p iam.Principal, workspace, id string) error {
	_, err := a.admit(ctx, p, employee.ExecutionScope{WorkspaceID: workspace}, id, false)
	if errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) || errors.Is(err, employee.ErrNotReady) {
		return authz.ErrForbidden
	}
	return err
}
