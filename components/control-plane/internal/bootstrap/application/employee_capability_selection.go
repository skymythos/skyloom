package application

import (
	"context"
	"errors"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// employeeCapabilitySelection 复用托管角色能力校验，并额外拒绝已弃用的旧注册表引用。
type employeeCapabilitySelection struct {
	capabilities managedRoleCapabilities
}

func (selection employeeCapabilitySelection) ValidateEmployeeCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, refs []assetlibrary.ManagedCapabilityReference) error {
	if err := selection.capabilities.validateCapabilities(ctx, principal, workspaceID, refs, true); err != nil {
		if errors.Is(err, assetlibrary.ErrForbidden) {
			return workspaceagent.ErrForbidden
		}
		return workspaceagent.ErrInvalid
	}
	return nil
}

var _ workspaceagent.EmployeeCapabilityValidator = employeeCapabilitySelection{}
