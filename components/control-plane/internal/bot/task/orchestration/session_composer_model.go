package remotetask

import (
	"context"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func (m *Manager) composerModel(ctx context.Context, p iam.Principal, intent CreateRequest, taskID string, reference *taskcontract.ModelRef) (ModelSelection, context.Context, error) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists {
		return ModelSelection{}, ctx, ErrTaskNotFound
	}
	if reference == nil {
		reference = &taskcontract.ModelRef{GatewayID: record.Model.GatewayID, Model: record.Model.Profile}
	}
	if record.Model.Source == "local_cli" {
		if reference.GatewayID != "" {
			return ModelSelection{}, ctx, taskcontract.ErrSessionModelUnavailable
		}
		authorized, err := m.authorizeCreationIntent(iam.WithPrincipal(ctx, p), intent)
		return cloneModelSelection(record.Model), authorized, err
	}
	if record.Request.PersonalProviderModel {
		return m.authorizeFrozenComposerModel(iam.WithPrincipal(ctx, p), record, *reference)
	}
	intent.CreatedByUserID = p.SubjectID
	intent.ModelRef = llmgateway.ModelRef{GatewayID: reference.GatewayID, Model: reference.Model}
	authorized, err := m.authorizeCreationIntent(iam.WithPrincipal(ctx, p), intent)
	if err != nil {
		return ModelSelection{}, ctx, err
	}
	if err = m.checkComposerModelQuota(authorized, p, intent.WorkspaceID, record.Model, *reference); err != nil {
		return ModelSelection{}, ctx, err
	}
	resolved, err := m.resolveModel(authorized, p.SubjectID, intent.ModelRef)
	if err != nil {
		return ModelSelection{}, ctx, taskcontract.ErrSessionModelUnavailable
	}
	protocol, compatible := llmgateway.SelectCLIProtocol(resolved.SupportedProtocols, []string{record.Model.Protocol})
	if !compatible {
		return ModelSelection{}, ctx, taskcontract.ErrSessionModelUnavailable
	}
	resolved.Protocol = protocol
	selected := modelSelection(resolved)
	frozen := record.Model
	if !sameComposerGateway(selected, frozen) {
		return ModelSelection{}, ctx, taskcontract.ErrSessionModelUnavailable
	}
	return selected, authorized, nil
}

func (m *Manager) authorizeFrozenComposerModel(ctx context.Context, record persistedRecord, reference taskcontract.ModelRef) (ModelSelection, context.Context, error) {
	if reference.GatewayID != record.Model.GatewayID || reference.Model != record.Model.Profile {
		return ModelSelection{}, ctx, taskcontract.ErrSessionModelUnavailable
	}
	authorized, err := m.authorizeCreationIntent(ctx, record.Request)
	if err != nil {
		return ModelSelection{}, ctx, err
	}
	if err = m.checkFrozenPersonalProviderTask(authorized, record); err != nil {
		return ModelSelection{}, ctx, err
	}
	return cloneModelSelection(record.Model), authorized, nil
}

func (m *Manager) checkComposerModelQuota(ctx context.Context, p iam.Principal, ws string, current ModelSelection, reference taskcontract.ModelRef) error {
	if reference.GatewayID == current.GatewayID && reference.Model == current.Profile {
		return nil
	}
	if m.modelPolicies == nil {
		return taskpolicy.ErrUnavailable
	}
	policies, err := m.modelPolicies.ListModelPolicies(ctx, p, ws)
	if err != nil {
		return taskpolicy.ErrUnavailable
	}
	for _, policy := range policies {
		selected := policy.ModelKey == reference.GatewayID+":"+reference.Model
		initial := policy.ModelKey == current.GatewayID+":"+current.Profile
		if (selected || initial) && (policy.MonthlyTokenLimit > 0 || policy.MonthlyCostLimitUSD > 0) {
			return taskcontract.ErrSessionModelUnavailable
		}
	}
	return nil
}

func sameComposerGateway(left, right ModelSelection) bool {
	return left.GatewayID == right.GatewayID && left.GatewayRevision == right.GatewayRevision && left.CredentialRevision == right.CredentialRevision && left.CredentialSource == right.CredentialSource && left.ProviderID == right.ProviderID && left.Protocol == right.Protocol
}
