package knowledgehttp

import (
	"context"
	"net/http"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type platformIndexedKnowledge struct {
	fakeKnowledge
	creations int
}

func (s *platformIndexedKnowledge) CreateKnowledgeBase(_ context.Context, _ domain.Principal, input domain.CreateKnowledgeBaseRequest) (domain.KnowledgeBase, error) {
	s.creations++
	return domain.KnowledgeBase{ID: "kb-platform", Name: input.Name, OwnerWorkspaceID: input.OwnerWorkspaceID,
		Embedding: &domain.WorkspaceEmbeddingBinding{GatewayID: "internal-gateway", ModelID: "internal-model", Dimension: 1024, CredentialRevision: 7}}, nil
}

func TestWorkspaceKnowledgeCreationDoesNotExposePlatformIndexConfiguration(t *testing.T) {
	service := &platformIndexedKnowledge{}
	handler := New(Config{Knowledge: service})
	principal := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-1"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", Role: iam.WorkspaceMember}}}
	for _, scope := range []string{"workspace", "public"} {
		body := `{"ownerWorkspaceId":"workspace-1","scope":"` + scope + `","name":"Knowledge"}`
		recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/create", body, principal)
		response := assertKnowledgeEnvelope(t, recorder, http.StatusCreated, "ok")
		if response.Data.(map[string]any)["id"] != "kb-platform" || strings.Contains(recorder.Body.String(), "embedding") || strings.Contains(recorder.Body.String(), "internal-model") {
			t.Fatalf("workspace response exposed platform configuration: %s", recorder.Body.String())
		}
	}
	before := service.creations
	legacyInput := `{"ownerWorkspaceId":"workspace-1","name":"Knowledge","embedding":{"gatewayId":"builtin-embedding","model":"BAAI/bge-m3"}}`
	recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/create", legacyInput, principal)
	assertKnowledgeEnvelope(t, recorder, http.StatusBadRequest, "request.invalid")
	if service.creations != before {
		t.Fatal("retired model selection reached the creation service")
	}
}
