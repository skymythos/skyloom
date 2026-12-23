package knowledgehttp

import (
	"context"
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
)

func TestCreateKnowledgeBaseWithoutRuntimeReportsConfigurationFailure(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := domain.New(domain.Config{
		Repository: repository,
		Backend:    unusedRuntimeBackend{},
		Cipher:     unusedRuntimeCipher{},
		ValidateWorkspace: func(_ context.Context, id string) error {
			if id != "workspace-1" {
				return domain.ErrNotFound
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Knowledge: service})
	principal := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin, Memberships: []iam.Membership{{WorkspaceID: "workspace-1", OrganizationID: "org-1", Role: iam.WorkspaceAdmin}}}
	recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/create", `{"ownerWorkspaceId":"workspace-1","scope":"workspace","name":"Lattice Hub","description":"AI-Native 的微服务引擎"}`, principal)
	assertKnowledgeEnvelope(t, recorder, http.StatusServiceUnavailable, "knowledge.runtime_not_configured")

	// 配置缺失不能改变管理端用于识别首次配置的 NotFound 合同。
	if _, err := service.GetOrganizationRuntime(t.Context(), domain.Principal{SystemAdmin: true}, "org-1"); err != domain.ErrNotFound {
		t.Fatalf("runtime lookup error=%v, want ErrNotFound", err)
	}
	// 真正不存在的 Workspace 仍按资源缺失返回 404。
	recorder = serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/create", `{"ownerWorkspaceId":"missing","name":"Lattice Hub"}`, principal)
	assertKnowledgeEnvelope(t, recorder, http.StatusNotFound, "knowledge.not_found")
}

func TestCreateKnowledgeBaseRejectsUnsupportedScopes(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	service, err := domain.New(domain.Config{Repository: repository, Backend: unusedRuntimeBackend{}, Cipher: unusedRuntimeCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Knowledge: service})
	principal := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	for _, scope := range []string{"self", "unknown"} {
		t.Run(scope, func(t *testing.T) {
			body := `{"ownerWorkspaceId":"workspace-1","scope":"` + scope + `","name":"Rejected"}`
			recorder := serveKnowledge(handler, http.MethodPost, "/api/v1/knowledge-base/create", body, principal)
			assertKnowledgeEnvelope(t, recorder, http.StatusBadRequest, "request.invalid")
		})
	}
	bases, err := repository.ListKnowledgeBases(t.Context())
	if err != nil || len(bases) != 0 {
		t.Fatalf("invalid creation wrote metadata: bases=%v err=%v", bases, err)
	}
}

// 未配置 Runtime 时必须在调用数据面或解密凭据之前失败；调用嵌入接口会使测试失败。
type unusedRuntimeBackend struct{ domain.Backend }
type unusedRuntimeCipher struct{ domain.Cipher }
