package agentshttp

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// modelCatalog 模拟平台网关的模型目录；err 非空时模拟网关不可用。
type modelCatalog struct {
	err error
}

func (m modelCatalog) ListWorkspaceModels(context.Context, string) ([]agentsservice.WorkerModel, error) {
	return []agentsservice.WorkerModel{{Key: "apigo::claude-sonnet-5", ModelID: "claude-sonnet-5", PricingKnown: true}}, m.err
}

// serveModels 用没有 Worker 的服务调用 model-list：模型列表只依赖平台网关。
func serveModels(catalog agentsservice.ModelCatalog, p iam.Principal, workspace string) *httptest.ResponseRecorder {
	h := Handler{Service: &agentsservice.Service{ModelCatalog: catalog}}
	r := httptest.NewRequest("GET", "/api/v1/cowork/model-list?workspaceId="+workspace, nil)
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// model-list 需要工作区读权限；没有 Worker 也能列出模型；网关不可用时返回 503。
func TestModelListRoute(t *testing.T) {
	outsider := iam.Principal{SubjectID: "o", WorkspaceIDs: []string{"other"}, Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}
	for _, tc := range []struct {
		name     string
		catalog  agentsservice.ModelCatalog
		p        iam.Principal
		status   int
		contains string
	}{
		{"member reads without a Worker", modelCatalog{}, workspaceMember(), 200, `"key":"apigo::claude-sonnet-5"`},
		{"no access", modelCatalog{}, outsider, 403, "cowork.forbidden"},
		{"gateway down", modelCatalog{err: agentsservice.ErrUnavailable}, workspaceMember(), 503, "cowork.unavailable"},
		{"no catalog", nil, workspaceMember(), 503, "cowork.unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serveModels(tc.catalog, tc.p, "w")
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body)
			}
		})
	}
}
