package knowledge

import (
	"context"
	"strings"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/google/uuid"
)

type SavePlatformModelRequest struct {
	ID               string                   `json:"id,omitempty"`
	GatewayID        string                   `json:"gatewayId"`
	GatewayModel     string                   `json:"gatewayModel"`
	DisplayName      string                   `json:"displayName"`
	Type             DataPlaneModelType       `json:"type"`
	Description      string                   `json:"description,omitempty"`
	Default          bool                     `json:"default,omitempty"`
	Parameters       DataPlaneModelParameters `json:"parameters"`
	ExpectedRevision uint64                   `json:"expectedRevision"`
}

func (s *Service) ListPlatformModels(ctx context.Context, principal Principal) ([]PlatformModel, error) {
	if !principal.PlatformOperator {
		return nil, ErrForbidden
	}
	return s.repository.ListPlatformModels(ctx)
}

func (s *Service) SavePlatformModel(ctx context.Context, principal Principal, request SavePlatformModelRequest) (PlatformModel, error) {
	if !principal.PlatformOperator {
		return PlatformModel{}, ErrForbidden
	}
	request.ID, request.GatewayID, request.GatewayModel, request.DisplayName = strings.TrimSpace(request.ID), strings.TrimSpace(request.GatewayID), strings.TrimSpace(request.GatewayModel), strings.TrimSpace(request.DisplayName)
	request.Description = strings.TrimSpace(request.Description)
	if s.gatewayModels == nil || request.GatewayID == "" || request.GatewayModel == "" || request.DisplayName == "" || !platformModelTypeValid(request.Type) || request.Parameters.MaxConcurrency < 0 {
		return PlatformModel{}, ErrInvalid
	}
	var gateway llmgateway.Gateway
	var err error
	if request.Type == DataPlaneModelEmbedding {
		gateway, err = s.gatewayModels.GetEmbeddingAdmin(ctx, request.GatewayID)
	} else {
		gateway, err = s.gatewayModels.GetAdmin(ctx, request.GatewayID)
	}
	if err != nil {
		return PlatformModel{}, err
	}
	gatewayModel, ok := gateway.Models[request.GatewayModel]
	if !ok {
		return PlatformModel{}, ErrInvalid
	}
	if request.Type == DataPlaneModelEmbedding {
		if gatewayModel.ModelID != request.GatewayModel || gatewayModel.EmbeddingDimension <= 0 {
			return PlatformModel{}, ErrInvalid
		}
		request.Parameters.EmbeddingDimension = gatewayModel.EmbeddingDimension
	} else if request.Parameters.EmbeddingDimension != 0 {
		return PlatformModel{}, ErrInvalid
	}
	if request.ID == "" {
		request.ID = uuid.NewString()
	} else if _, err = uuid.Parse(request.ID); err != nil {
		return PlatformModel{}, ErrInvalid
	}
	return s.repository.SavePlatformModel(ctx, PlatformModel{ID: request.ID, GatewayID: request.GatewayID, GatewayModel: request.GatewayModel, DisplayName: request.DisplayName, Type: request.Type, Description: request.Description, Default: request.Default, Parameters: request.Parameters, UpdatedBy: principal.SubjectID, UpdatedAt: s.now().UTC()}, request.ExpectedRevision)
}

func platformModelTypeValid(value DataPlaneModelType) bool {
	switch value {
	case DataPlaneModelChat, DataPlaneModelEmbedding, DataPlaneModelRerank, DataPlaneModelVLLM:
		return true
	default:
		return false
	}
}
