package knowledge_test

import (
	"context"
	"errors"
	"testing"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

type fixedGatewayModels struct {
	embedding llmgateway.Gateway
}

func (f fixedGatewayModels) GetAdmin(context.Context, string) (llmgateway.Gateway, error) {
	return llmgateway.Gateway{}, knowledge.ErrNotFound
}
func (f fixedGatewayModels) GetEmbeddingAdmin(_ context.Context, id string) (llmgateway.Gateway, error) {
	if id != f.embedding.ID {
		return llmgateway.Gateway{}, knowledge.ErrNotFound
	}
	return f.embedding, nil
}
func (fixedGatewayModels) ResolveWorkspaceModel(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
	return llmgateway.ResolvedModel{}, errors.New("not used")
}

func TestPlatformEmbeddingUsesGatewayModelIDAndDimensionVerbatim(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	resolver := fixedGatewayModels{embedding: llmgateway.Gateway{ID: "embedding", Kind: llmgateway.GatewayKindEmbedding, Models: map[string]llmgateway.Model{
		"BAAI/bge-m3":  {ModelID: "BAAI/bge-m3", EmbeddingDimension: 1024},
		"vendor/other": {ModelID: "vendor/other", EmbeddingDimension: 768},
		"invalid":      {ModelID: "different", EmbeddingDimension: 0},
	}}}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: &testBackend{}, Cipher: testCipher{}, GatewayModels: resolver})
	if err != nil {
		t.Fatal(err)
	}
	operator := knowledge.Principal{SubjectID: "operations", PlatformOperator: true}
	saved, err := service.SavePlatformModel(t.Context(), operator, knowledge.SavePlatformModelRequest{GatewayID: "embedding", GatewayModel: "BAAI/bge-m3", DisplayName: "BAAI/bge-m3", Type: knowledge.DataPlaneModelEmbedding, Default: true, Parameters: knowledge.DataPlaneModelParameters{EmbeddingDimension: 999}})
	if err != nil || saved.GatewayModel != "BAAI/bge-m3" || saved.Parameters.EmbeddingDimension != 1024 {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	other, err := service.SavePlatformModel(t.Context(), operator, knowledge.SavePlatformModelRequest{GatewayID: "embedding", GatewayModel: "vendor/other", DisplayName: "vendor/other", Type: knowledge.DataPlaneModelEmbedding})
	if err != nil || other.GatewayModel != "vendor/other" || other.Parameters.EmbeddingDimension != 768 {
		t.Fatalf("other=%#v err=%v", other, err)
	}
	for _, model := range []string{"missing", "invalid"} {
		if _, saveErr := service.SavePlatformModel(t.Context(), operator, knowledge.SavePlatformModelRequest{GatewayID: "embedding", GatewayModel: model, DisplayName: model, Type: knowledge.DataPlaneModelEmbedding}); !errors.Is(saveErr, knowledge.ErrInvalid) {
			t.Fatalf("embedding model %q error=%v, want ErrInvalid", model, saveErr)
		}
	}
}
