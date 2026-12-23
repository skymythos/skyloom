package llmgateway

import (
	"context"
	"time"
)

// DeleteGatewayRequest 归档指定版本的空 LLM 网关，保留凭据历史与旧引用。
type DeleteGatewayRequest struct {
	GatewayID        string `json:"gatewayId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (r *Registry) preserveGatewayEnabled(ctx context.Context, request *SaveRequest) error {
	if request.ExpectedRevision == 0 || request.Gateway.Enabled != nil {
		return nil
	}
	current, err := r.repository.GetGateway(ctx, request.Gateway.ID)
	if err != nil {
		return err
	}
	if current.Revision != request.ExpectedRevision {
		return ErrRevisionConflict
	}
	request.Gateway.Enabled = current.Enabled
	return nil
}

func gatewayEnabled(gateway Gateway) bool {
	return !gateway.Deleted && (gateway.Enabled == nil || *gateway.Enabled)
}

func (r *Registry) getEnabledGateway(ctx context.Context, id string, kind GatewayKind) (Gateway, error) {
	gateway, err := r.getGatewayKind(ctx, id, kind)
	if err != nil {
		return Gateway{}, err
	}
	if !gatewayEnabled(gateway) {
		return Gateway{}, ErrGatewayDisabled
	}
	return gateway, nil
}

// Delete 以 CAS 归档无模型且不被活跃默认配置引用的自定义 LLM 网关。
func (r *Registry) Delete(ctx context.Context, request DeleteGatewayRequest) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	if !idPattern.MatchString(request.GatewayID) || request.ExpectedRevision == 0 {
		return ErrInvalid
	}
	return r.repository.DeleteGateway(ctx, request.GatewayID, request.ExpectedRevision)
}

func validateGatewayDeletion(gateway Gateway, expected uint64) error {
	if gateway.Deleted {
		return ErrNotFound
	}
	if gateway.Revision != expected {
		return ErrRevisionConflict
	}
	if gateway.Kind != GatewayKindLLM || gateway.Source != GatewaySourceCustom {
		return ErrInvalid
	}
	if len(gateway.Models) > 0 {
		return ErrGatewayInUse
	}
	return nil
}

func (r *FileRepository) DeleteGateway(ctx context.Context, id string, expected uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	gateway, found := r.gateways[id]
	if !found {
		return ErrNotFound
	}
	if err := validateGatewayDeletion(gateway, expected); err != nil {
		return err
	}
	if r.gatewayHasReferences(id) {
		return ErrGatewayInUse
	}
	next := &FileRepository{gateways: r.cloneGateways(), credentials: r.cloneCredentials(), platformCredentials: r.clonePlatformCredentials(), workspaceCredentials: r.cloneWorkspaceCredentials()}
	gateway.Deleted, gateway.Revision = true, gateway.Revision+1
	enabled := false
	gateway.Enabled = &enabled
	next.gateways[id] = gateway
	next.revokeGatewayCredentials(id, time.Now().UTC())
	if err := persistFile(r.path, next.gateways, next.credentials, next.platformCredentials, next.workspaceCredentials, r.platformAgentModel, r.developerAgentCLIProfiles); err != nil {
		return err
	}
	r.gateways, r.credentials = next.gateways, next.credentials
	r.platformCredentials, r.workspaceCredentials = next.platformCredentials, next.workspaceCredentials
	return nil
}

func (r *FileRepository) gatewayHasReferences(id string) bool {
	if r.platformAgentModel != nil && r.platformAgentModel.GatewayID == id {
		return true
	}
	for _, profile := range r.developerAgentCLIProfiles {
		if profile.Enabled && profile.GatewayID == id {
			return true
		}
	}
	return false
}
