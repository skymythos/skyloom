package knowledge_test

import (
	"context"
	"encoding/json"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type graphTestBackend struct {
	*documentWorkspaceTestBackend
	graph      knowledge.Graph
	calls      int
	target     knowledge.BackendTarget
	request    knowledge.GraphRequest
	duringRead func()
}

func (b *graphTestBackend) GetGraph(_ context.Context, target knowledge.BackendTarget, request knowledge.GraphRequest) (knowledge.Graph, error) {
	b.calls++
	b.target = target
	b.request = request
	if b.duringRead != nil {
		b.duringRead()
	}
	return b.graph, nil
}
func graphFixture(t *testing.T) (*knowledge.Service, *graphTestBackend, knowledge.Principal, knowledge.KnowledgeBase, knowledge.GraphSource) {
	t.Helper()
	backend := &graphTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend()}
	service, err := knowledge.New(knowledge.Config{Repository: knowledgetest.NewMemoryRepository(), Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	_, err = service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SubjectID: "system", SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "server-only"})
	if err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.SaveDocumentDraft(t.Context(), owner, knowledge.SaveDocumentDraftInput{KnowledgeBaseID: base.ID, Title: "Published title", Content: "Knowledge uses LightRAG"})
	if err != nil {
		t.Fatal(err)
	}
	revision, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: draft.ID, ExpectedDraftRevision: draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	source := knowledge.GraphSource{DocumentID: draft.ID, VersionID: revision.ID, ChunkID: "chunk-1", Content: "Knowledge uses LightRAG", Title: "untrusted title"}
	backend.graph = knowledge.Graph{Nodes: []knowledge.GraphNode{{ID: "Knowledge", Label: "Knowledge", Sources: []knowledge.GraphSource{source}}, {ID: "LightRAG", Label: "LightRAG", Sources: []knowledge.GraphSource{source}}}, Edges: []knowledge.GraphEdge{{ID: "edge-1", Source: "Knowledge", Target: "LightRAG", Label: "uses", Weight: 1, Sources: []knowledge.GraphSource{source}}}}
	return service, backend, owner, base, source
}
func TestGraphUsesCurrentReadAccessAndPublishedRevision(t *testing.T) {
	s, b, owner, base, source := graphFixture(t)
	graph, err := s.GetGraph(t.Context(), owner, knowledge.GraphRequest{KnowledgeBaseID: base.ID})
	if err != nil || len(graph.Nodes) != 2 || len(graph.Edges) != 1 {
		t.Fatalf("graph=%+v err=%v", graph, err)
	}
	if graph.Nodes[0].Sources[0].Title != "Published title" || graph.Nodes[0].Sources[0].DocumentRevisionID != source.VersionID {
		t.Fatalf("source was not projected from published revision: %+v", graph)
	}
	if b.target.Namespace != base.DraftBackendKBID || b.target.OrganizationID != "org-a" || b.request.MaxDepth != 2 || b.request.MaxNodes != 100 {
		t.Fatalf("wrong request routing: %+v %+v", b.target, b.request)
	}
	for _, principal := range []knowledge.Principal{{}, {SubjectID: "foreign", OrganizationIDs: []string{"org-other"}, WorkspaceIDs: []string{"workspace-a"}}, {SubjectID: "peer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}}} {
		_, err = s.GetGraph(t.Context(), principal, knowledge.GraphRequest{KnowledgeBaseID: base.ID})
		if !errors.Is(err, knowledge.ErrForbidden) {
			t.Fatalf("principal=%+v err=%v", principal, err)
		}
	}
	if b.calls != 1 {
		t.Fatalf("unauthorized callers reached backend %d times", b.calls)
	}
}
func TestGraphRechecksGrantAfterRead(t *testing.T) {
	s, b, owner, base, _ := graphFixture(t)
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}}
	grant, err := s.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetGraph(t.Context(), viewer, knowledge.GraphRequest{KnowledgeBaseID: base.ID}); err != nil {
		t.Fatal(err)
	}
	b.duringRead = func() {
		if err := s.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.GetGraph(t.Context(), viewer, knowledge.GraphRequest{KnowledgeBaseID: base.ID}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("revoked grant returned graph: %v", err)
	}
}
func TestGraphFiltersWholeMergedRecordsAndDanglingEdges(t *testing.T) {
	s, b, owner, base, source := graphFixture(t)
	stale := source
	stale.VersionID = "old-version"
	stale.Content = "private stale content"
	b.graph.Nodes[0].Description = "merged stale content"
	b.graph.Nodes[0].Sources = append(b.graph.Nodes[0].Sources, stale)
	graph, err := s.GetGraph(t.Context(), owner, knowledge.GraphRequest{KnowledgeBaseID: base.ID})
	if err != nil || len(graph.Nodes) != 1 || graph.Nodes[0].ID != "LightRAG" || len(graph.Edges) != 0 || !graph.IsTruncated {
		t.Fatalf("unsafe filter result=%+v err=%v", graph, err)
	}
	encoded, _ := json.Marshal(graph)
	if strings.Contains(string(encoded), "stale") {
		t.Fatal("merged description leaked")
	}
	b.graph.Nodes[0].Sources = []knowledge.GraphSource{source}
	b.graph.Nodes[0].Description = "current"
	foreign := source
	foreign.DocumentID = "other-base-document"
	b.graph.Edges[0].Sources = []knowledge.GraphSource{source, foreign}
	graph, err = s.GetGraph(t.Context(), owner, knowledge.GraphRequest{KnowledgeBaseID: base.ID})
	if err != nil || len(graph.Nodes) != 2 || len(graph.Edges) != 0 {
		t.Fatalf("cross-document edge leaked: %+v %v", graph, err)
	}
}
func TestGraphExcludesDocumentArchivedDuringBackendRead(t *testing.T) {
	s, b, owner, base, source := graphFixture(t)
	b.duringRead = func() {
		if err := s.ArchiveWorkspaceDocument(t.Context(), owner, knowledge.ArchiveDocumentInput{KnowledgeBaseID: base.ID, DocumentID: source.DocumentID, ExpectedDraftRevision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	graph, err := s.GetGraph(t.Context(), owner, knowledge.GraphRequest{KnowledgeBaseID: base.ID})
	if err != nil || len(graph.Nodes) != 0 || len(graph.Edges) != 0 {
		t.Fatalf("archived source leaked: %+v %v", graph, err)
	}
}
func TestGraphRejectsUnboundedRequestsAndMalformedBackend(t *testing.T) {
	s, b, p, base, _ := graphFixture(t)
	for _, input := range []knowledge.GraphRequest{{}, {KnowledgeBaseID: base.ID, MaxNodes: 201}, {KnowledgeBaseID: base.ID, MaxDepth: 4}, {KnowledgeBaseID: base.ID, Query: strings.Repeat("中", 257)}} {
		if _, err := s.GetGraph(t.Context(), p, input); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("accepted %+v: %v", input, err)
		}
	}
	if b.calls != 0 {
		t.Fatal("invalid request reached backend")
	}
	b.graph.Nodes = append(b.graph.Nodes, b.graph.Nodes[0])
	if _, err := s.GetGraph(t.Context(), p, knowledge.GraphRequest{KnowledgeBaseID: base.ID}); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("duplicate node accepted: %v", err)
	}
}
func TestLightRAGGraphSignsBodyAndMapsUnsupported(t *testing.T) {
	key := []byte("namespace-assertion-key-at-least-32-bytes-long")
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Error(readErr)
		}
		verifyNamespaceAssertion(t, r, key, body)
		if r.Method != http.MethodPost || r.URL.Path != knowledge.LightRAGInternalPrefix+"/graph" || r.URL.RawQuery != "" {
			t.Errorf("unscoped graph request: %s", r.URL)
		}
		var input struct {
			Label    string `json:"label"`
			MaxDepth int    `json:"max_depth"`
			MaxNodes int    `json:"max_nodes"`
		}
		if err := json.Unmarshal(body, &input); err != nil {
			t.Error(err)
		}
		if input.Label != "*" || input.MaxDepth != 2 || input.MaxNodes != 100 {
			t.Errorf("input=%+v", input)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"nodes":[],"edges":[],"is_truncated":false}`))
	}))
	defer server.Close()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), key)
	if err != nil {
		t.Fatal(err)
	}
	target := knowledge.BackendTarget{BaseURL: server.URL, APIKey: "machine-key", OrganizationID: "org-a", Namespace: "kb_550e8400e29b41d4a716446655440000", KnowledgeBaseID: "550e8400e29b41d4a716446655440000", Scope: knowledge.KnowledgeScopeWorkspace, OwnerID: "workspace-a", WorkspaceID: "workspace-a"}
	graph, err := backend.GetGraph(t.Context(), target, knowledge.GraphRequest{KnowledgeBaseID: "base"})
	if err != nil || graph.Nodes == nil || graph.Edges == nil {
		t.Fatalf("graph=%+v err=%v", graph, err)
	}
	status = http.StatusNotFound
	if _, err = backend.GetGraph(t.Context(), target, knowledge.GraphRequest{KnowledgeBaseID: "base"}); !errors.Is(err, knowledge.ErrGraphUnsupported) {
		t.Fatalf("missing capability became empty graph: %v", err)
	}
}

func TestGraphPrivateScopeDoesNotInheritWorkspaceAdminRead(t *testing.T) {
	s, b, owner, base, _ := graphFixture(t)
	stored, err := knowledge.GetRepository(s).GetKnowledgeBase(t.Context(), base.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Scope = knowledge.KnowledgeScopeSelf
	stored.OwnerSubjectID = owner.SubjectID
	if err = knowledge.GetRepository(s).UpdateKnowledgeBase(t.Context(), stored, stored.Revision); err != nil {
		t.Fatal(err)
	}
	peer := owner
	peer.SubjectID = "other-admin"
	if _, err = s.GetGraph(t.Context(), peer, knowledge.GraphRequest{KnowledgeBaseID: base.ID}); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("workspace admin read personal graph: %v", err)
	}
	if b.calls != 0 {
		t.Fatal("private graph reached data plane")
	}
	stored, err = knowledge.GetRepository(s).GetKnowledgeBase(t.Context(), base.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Scope = knowledge.KnowledgeScopePublic
	if err = knowledge.GetRepository(s).UpdateKnowledgeBase(t.Context(), stored, stored.Revision); err != nil {
		t.Fatal(err)
	}
	reader := knowledge.Principal{SubjectID: "reader", OrganizationIDs: []string{"org-a"}}
	if _, err = s.GetGraph(t.Context(), reader, knowledge.GraphRequest{KnowledgeBaseID: base.ID}); err != nil {
		t.Fatalf("org public graph rejected: %v", err)
	}
}
