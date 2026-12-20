package knowledgehttp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type graphKnowledge struct {
	fakeKnowledge
	calls int
	input domain.GraphRequest
	err   error
}

func (f *graphKnowledge) GetGraph(_ context.Context, p domain.Principal, input domain.GraphRequest) (domain.Graph, error) {
	f.calls++
	f.input = input
	return domain.Graph{Nodes: []domain.GraphNode{}, Edges: []domain.GraphEdge{}}, f.err
}
func TestGraphHTTPStrictBodyAuthenticationAndErrors(t *testing.T) {
	service := &graphKnowledge{}
	h := New(Config{Knowledge: service})
	principal := iam.Principal{SubjectID: "viewer", WorkspaceIDs: []string{"workspace"}}
	const route = "/api/v1/knowledge-base/graph"
	valid := `{"knowledgeBaseId":"kb-1","query":"LightRAG","maxDepth":2,"maxNodes":100}`
	body := assertKnowledgeEnvelope(t, serveKnowledge(h, http.MethodPost, route, valid, principal), 200, "ok")
	data := body.Data.(map[string]any)
	if service.input.KnowledgeBaseID != "kb-1" || service.input.Query != "LightRAG" || data["nodes"] == nil || data["edges"] == nil || data["isTruncated"] != false {
		t.Fatalf("wrong graph response: %+v input=%+v", data, service.input)
	}
	for _, invalid := range []string{`{}`, `{"knowledgeBaseId":" "}`, `{"knowledgeBaseId":"kb","namespace":"other"}`, `{"knowledgeBaseId":"kb","maxNodes":0}`, `{"knowledgeBaseId":"kb","maxNodes":201}`, `{"knowledgeBaseId":"kb","maxDepth":0}`, `{"knowledgeBaseId":"kb","maxDepth":4}`, `{"knowledgeBaseId":"kb","query":"` + strings.Repeat("x", 257) + `"}`} {
		assertKnowledgeEnvelope(t, serveKnowledge(h, http.MethodPost, route, invalid, principal), 400, "request.invalid")
	}
	if service.calls != 1 {
		t.Fatalf("invalid inputs reached service: %d", service.calls)
	}
	assertKnowledgeEnvelope(t, serveKnowledge(h, http.MethodPost, route, valid, iam.Principal{}), 401, "auth.unauthenticated")
	for _, test := range []struct {
		err    error
		status int
		code   string
	}{{domain.ErrForbidden, 403, "knowledge.forbidden"}, {domain.ErrGraphUnsupported, 501, "knowledge.graph_unsupported"}, {domain.ErrBackendUnavailable, 502, "knowledge.backend_unavailable"}} {
		service.err = test.err
		assertKnowledgeEnvelope(t, serveKnowledge(h, http.MethodPost, route, valid, principal), test.status, test.code)
	}
}

func FuzzKnowledgeGraphStrictRequestAndDraftMapping(f *testing.F) {
	f.Add(`{"knowledgeBaseId":"kb-1","query":"LightRAG","maxDepth":2,"maxNodes":100}`, "doc.md")
	f.Add(`{"knowledgeBaseId":"kb","unknown":true}`, "../escape")
	f.Fuzz(func(_ *testing.T, payload, docPath string) {
		h := New(Config{Knowledge: &graphKnowledge{}})
		principal := iam.Principal{SubjectID: "viewer", WorkspaceIDs: []string{"workspace"}}
		_ = serveKnowledge(h, http.MethodPost, "/api/v1/knowledge-base/graph", payload, principal)
		var draft saveDraftRequest
		if json.Unmarshal([]byte(payload), &draft) == nil {
			draft.Path = docPath
			_ = draft.domain()
		}
	})
}
