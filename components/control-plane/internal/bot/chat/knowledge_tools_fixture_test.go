package workspaceagent_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

type knowledgeToolsBackend struct {
	knowledge.Backend
	mu         sync.Mutex
	sources    map[string][]byte
	stores     int
	indexes    int
	status     string
	err        error
	publishErr error
}

func (b *knowledgeToolsBackend) CreateDraft(_ context.Context, _ knowledge.BackendTarget, input knowledge.CreateDraftRequest) (knowledge.BackendKnowledgeBase, error) {
	return knowledge.BackendKnowledgeBase{ID: input.Namespace}, nil
}

func (b *knowledgeToolsBackend) StoreDocumentSource(_ context.Context, target knowledge.BackendTarget, document, source, _ string, content []byte, contentType string) (knowledge.BackendSource, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return knowledge.BackendSource{}, b.err
	}
	key := "org/" + target.OrganizationID + "/knowledge/" + document + "/" + source
	b.sources[key] = append([]byte(nil), content...)
	b.stores++
	digest := sha256.Sum256(content)
	return knowledge.BackendSource{ObjectKey: key, ContentType: contentType, SHA256: hex.EncodeToString(digest[:])}, nil
}

func (b *knowledgeToolsBackend) ReadDocumentSource(_ context.Context, _ knowledge.BackendTarget, source knowledge.BackendSource) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.sources[source.ObjectKey]...), nil
}

func (b *knowledgeToolsBackend) PublishDocumentRevision(_ context.Context, _ knowledge.BackendTarget, _, document, revision, _, _ string, _ knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.indexes++
	return knowledge.BackendPublishedRevision{DocumentID: document, VersionID: revision, BuildID: "build-" + revision, Status: b.status}, b.publishErr
}

func (b *knowledgeToolsBackend) GetDocumentRevisionStatus(_ context.Context, _ knowledge.BackendTarget, document, revision string) (knowledge.BackendPublishedRevision, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now().UTC()
	return knowledge.BackendPublishedRevision{DocumentID: document, VersionID: revision, Status: b.status, CheckedAt: &now}, b.err
}

func (b *knowledgeToolsBackend) DeleteDocumentRevision(context.Context, knowledge.BackendTarget, string, string) error {
	return nil
}

type knowledgeToolsCipher struct{}

func (knowledgeToolsCipher) Version() string { return "test" }
func (knowledgeToolsCipher) Wrap(_ context.Context, value, _ []byte) (string, error) {
	return base64.StdEncoding.EncodeToString(value), nil
}
func (knowledgeToolsCipher) Unwrap(_ context.Context, _, value string, _ []byte) ([]byte, error) {
	return base64.StdEncoding.DecodeString(value)
}

type knowledgeToolsFixture struct {
	*discoveryFixture
	service    *knowledge.Service
	repository *knowledgetest.MemoryRepository
	backend    *knowledgeToolsBackend
	base       knowledge.KnowledgeBase
}

func newKnowledgeToolsFixture(t *testing.T) *knowledgeToolsFixture {
	t.Helper()
	f := newDiscoveryFixture(t)
	f.principal.Memberships = []iam.Membership{{UserID: "user-a", OrganizationID: "org-a", WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}
	f.principal.PlatformRole = iam.PlatformRoleAdmin
	f.principals.principal = f.principal
	backend := &knowledgeToolsBackend{sources: map[string][]byte{}, status: "ready"}
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: knowledgeToolsCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SubjectID: "system", SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://knowledge.invalid", APIKey: "test-runtime"}); err != nil {
		t.Fatal(err)
	}
	actor := workspaceagent.KnowledgeToolPrincipal(f.principal, "workspace-a")
	base, err := service.CreateKnowledgeBase(t.Context(), actor, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Name: "Common Tools"})
	if err != nil {
		t.Fatal(err)
	}
	f.worker.ConfigPtrForTest().ProjectTools = nil
	f.worker.ConfigPtrForTest().KnowledgeTools = &workspaceagent.KnowledgeTools{Service: service}
	return &knowledgeToolsFixture{discoveryFixture: f, service: service, repository: repository, backend: backend, base: base}
}

func knowledgeCall(t *testing.T, f *knowledgeToolsFixture, tools []agentruntime.RuntimeTool, name string, input any) map[string]any {
	t.Helper()
	call := discoveryCall(f.discoveryFixture, name, knowledgeArguments(t, input))
	output, err := localTool(tools, name).Execute(iam.WithPrincipal(t.Context(), f.principal), call)
	if err != nil {
		t.Fatal(err)
	}
	return knowledgeOutput(t, output)
}

func knowledgeArguments(t *testing.T, input any) json.RawMessage {
	t.Helper()
	value, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func knowledgeOutput(t *testing.T, output json.RawMessage) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(output, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func knowledgeSaveInput(f *knowledgeToolsFixture) map[string]any {
	return map[string]any{"knowledgeBaseId": f.base.ID, "path": "easy-filebeat-optimization-plan.md", "title": "优化方案", "content": "# 优化方案\n先验证 Reader 行拼接。", "expectedRevision": 0}
}

func knowledgeDocument(t *testing.T, output map[string]any) map[string]any {
	t.Helper()
	if output["status"] != "ok" {
		t.Fatalf("工具失败: %#v", output)
	}
	document, ok := output["document"].(map[string]any)
	if !ok || document["id"] == "" {
		t.Fatalf("缺少文档身份: %#v", output)
	}
	return document
}
