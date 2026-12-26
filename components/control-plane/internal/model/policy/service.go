// Package modelpolicy 拥有工作区模型额度策略与用途选择，变更与审计在同一事务提交。
package modelpolicy

import (
	"context"
	"errors"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid   = errors.New("invalid workspace experience value")
	ErrForbidden = errors.New("workspace experience operation forbidden")
	ErrConflict  = errors.New("workspace experience revision conflict")
	ErrNotFound  = errors.New("workspace experience state not found")
)

type ModelPurpose string

const ModelPurposeWorkspaceAgent ModelPurpose = "workspace-agent"
const workspaceAgentModelPolicyPrefix = "workspace-agent:"

type ModelPolicy struct {
	WorkspaceID         string    `json:"workspaceId"`
	ModelKey            string    `json:"modelKey"`
	Enabled             bool      `json:"enabled"`
	MonthlyTokenLimit   uint64    `json:"monthlyTokenLimit"`
	MonthlyCostLimitUSD float64   `json:"monthlyCostLimitUsd"`
	Revision            uint64    `json:"revision"`
	UpdatedBy           string    `json:"updatedBy"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type ModelPurposeSelection struct {
	WorkspaceID string       `json:"workspaceId"`
	Purpose     ModelPurpose `json:"purpose"`
	ModelKey    string       `json:"modelKey"`
	Revision    uint64       `json:"revision"`
	UpdatedBy   string       `json:"updatedBy"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

type SelectWorkspaceAgentModelRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	ModelKey         string `json:"modelKey"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type SaveModelPolicyRequest struct {
	WorkspaceID         string  `json:"workspaceId"`
	ModelKey            string  `json:"modelKey"`
	Enabled             bool    `json:"enabled"`
	MonthlyTokenLimit   uint64  `json:"monthlyTokenLimit"`
	MonthlyCostLimitUSD float64 `json:"monthlyCostLimitUsd"`
	ExpectedRevision    uint64  `json:"expectedRevision"`
}

type Repository interface {
	ListModelPolicies(context.Context, string) ([]ModelPolicy, error)
	SaveModelPolicy(context.Context, ModelPolicy, uint64) (ModelPolicy, error)
	GetModelPurposeSelection(context.Context, string, ModelPurpose) (*ModelPurposeSelection, error)
	SelectModelPurpose(context.Context, ModelPurposeSelection, uint64) (ModelPurposeSelection, error)
}
type Service struct {
	repository Repository
	now        func() time.Time
	catalog    ModelCatalog
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, now: time.Now}, nil
}
func allowed(principal identity.Principal, workspaceID string) bool {
	return principal.SubjectID != "" && (principal.HasRole(identity.RoleSystemAdmin) || principal.CanAccessWorkspace(workspaceID))
}
func canManageWorkspace(ctx context.Context, principal identity.Principal, workspaceID string) bool {
	return principal.CanManageWorkspace(workspaceID) || identity.HasAuthorizerGrant(ctx, identity.GrantWorkspaceSettingsManage, workspaceID)
}
func (s *Service) ListModelPolicies(ctx context.Context, principal identity.Principal, workspaceID string) ([]ModelPolicy, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !allowed(principal, workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.ListModelPolicies(ctx, workspaceID)
}
func (s *Service) SaveModelPolicy(ctx context.Context, principal identity.Principal, request SaveModelPolicyRequest) (ModelPolicy, error) {
	request.WorkspaceID, request.ModelKey = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ModelKey)
	if !canManageWorkspace(ctx, principal, request.WorkspaceID) {
		return ModelPolicy{}, ErrForbidden
	}
	if request.ModelKey == "" || len(request.ModelKey) > 240 || strings.HasPrefix(request.ModelKey, workspaceAgentModelPolicyPrefix) || request.MonthlyCostLimitUSD < 0 {
		return ModelPolicy{}, ErrInvalid
	}
	value := ModelPolicy{WorkspaceID: request.WorkspaceID, ModelKey: request.ModelKey, Enabled: request.Enabled, MonthlyTokenLimit: request.MonthlyTokenLimit, MonthlyCostLimitUSD: request.MonthlyCostLimitUSD, UpdatedBy: principal.SubjectID, UpdatedAt: s.now().UTC()}
	return s.repository.SaveModelPolicy(ctx, value, request.ExpectedRevision)
}
