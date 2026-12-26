package modelpolicy

import (
	"context"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

const ModelPurposeExecutionDefault ModelPurpose = "execution-default"

type ModelCatalog interface {
	ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error)
}

func (s *Service) SetCatalog(catalog ModelCatalog) error {
	if catalog == nil {
		return ErrInvalid
	}
	s.catalog = catalog
	return nil
}

// GetDefault 返回覆盖值；空模型表示沿用平台目录默认值，始终不含密钥。
func (s *Service) GetDefault(ctx context.Context, principal identity.Principal, workspaceID string) (ModelPurposeSelection, error) {
	if !allowed(principal, workspaceID) {
		return ModelPurposeSelection{}, ErrForbidden
	}
	value, err := s.repository.GetModelPurposeSelection(ctx, workspaceID, ModelPurposeExecutionDefault)
	if err != nil {
		return ModelPurposeSelection{}, err
	}
	if value == nil {
		return ModelPurposeSelection{WorkspaceID: workspaceID, Purpose: ModelPurposeExecutionDefault}, nil
	}
	return *value, nil
}

func (s *Service) SelectDefault(ctx context.Context, principal identity.Principal, request SelectWorkspaceAgentModelRequest) (ModelPurposeSelection, error) {
	request.WorkspaceID, request.ModelKey = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ModelKey)
	if !canManageWorkspace(ctx, principal, request.WorkspaceID) {
		return ModelPurposeSelection{}, ErrForbidden
	}
	if request.ModelKey != "" {
		if err := s.validateDefault(ctx, request.WorkspaceID, request.ModelKey); err != nil {
			return ModelPurposeSelection{}, err
		}
	}
	value := ModelPurposeSelection{WorkspaceID: request.WorkspaceID, Purpose: ModelPurposeExecutionDefault, ModelKey: request.ModelKey, UpdatedBy: principal.SubjectID, UpdatedAt: s.now().UTC()}
	return s.repository.SelectModelPurpose(ctx, value, request.ExpectedRevision)
}

func (s *Service) validateDefault(ctx context.Context, workspaceID, modelKey string) error {
	if s.catalog == nil {
		return ErrNotFound
	}
	gateways, err := s.catalog.ListAvailable(ctx)
	if err != nil {
		return err
	}
	if !catalogContains(gateways, modelKey) {
		return ErrInvalid
	}
	policies, err := s.repository.ListModelPolicies(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, policy := range policies {
		if policy.ModelKey == modelKey && !policy.Enabled {
			return ErrForbidden
		}
	}
	return nil
}

func catalogContains(gateways []llmgateway.AvailableGateway, modelKey string) bool {
	for _, gateway := range gateways {
		for model := range gateway.Models {
			if gateway.ID+":"+model == modelKey {
				return true
			}
		}
	}
	return false
}

// DefaultModelKey 仅供已完成工作区授权的执行入口读取新任务默认值。
func (s *Service) DefaultModelKey(ctx context.Context, workspaceID string) (string, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok {
		return "", ErrForbidden
	}
	value, err := s.GetDefault(ctx, principal, workspaceID)
	if err != nil || value.ModelKey == "" {
		return "", err
	}
	return value.ModelKey, s.validateDefault(ctx, workspaceID, value.ModelKey)
}

// AllowModel 由已完成准入的执行入口检查新执行范围，不解析任何凭据。
func (s *Service) AllowModel(ctx context.Context, workspaceID, modelKey string) error {
	policies, err := s.repository.ListModelPolicies(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, policy := range policies {
		if policy.ModelKey == modelKey && !policy.Enabled {
			return ErrForbidden
		}
	}
	return nil
}
