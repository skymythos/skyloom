package agentshttp

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// artifactRunStore 只有工作区 w 中的一个 Run，它有一个产物。
type artifactRunStore struct{ agentsservice.Store }

func (artifactRunStore) GetRun(_ context.Context, workspace, id string) (automation.Run, error) {
	if workspace != "w" || id != "automation-0123456789abcdef0123456789abcdef" {
		return automation.Run{}, agentsservice.ErrNotFound
	}
	files := []any{map[string]any{"uri": "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/n/a1/out.txt", "name": "out.txt"}}
	return automation.Run{ID: "automation-0123456789abcdef0123456789abcdef", WorkspaceID: "w", Nodes: []automation.NodeResult{{ID: "n", Output: map[string]any{"files": files}}}}, nil
}

type stubSigner struct{}

func (stubSigner) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://objects.example/b/" + key + "?X-Amz-Signature=s", nil
}

// artifact-download 只为本工作区 Run 自己的产物返回链接。
func TestArtifactDownloadRoute(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{Store: artifactRunStore{}, Artifacts: agentsservice.Artifacts{Signer: stubSigner{}, Bucket: "b"}}}
	outsider := iam.Principal{SubjectID: "o", WorkspaceIDs: []string{"other"}, Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}
	for _, tc := range []struct {
		name, workspace, uri string
		principal            iam.Principal
		status               int
		contains             string
	}{
		{"own artifact", "w", "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/n/a1/out.txt", workspaceMember(), 200, `"url":"https://objects.example/b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/n/a1/out.txt?X-Amz-Signature=s"`},
		{"uri not in run", "w", "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/n/a1/secret.txt", workspaceMember(), 404, "cowork.not_found"},
		{"other workspace", "other", "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/n/a1/out.txt", outsider, 404, "cowork.not_found"},
		{"no workspace access", "w", "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/n/a1/out.txt", outsider, 403, "cowork.forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{"workspaceId": {tc.workspace}, "runId": {"automation-0123456789abcdef0123456789abcdef"}, "uri": {tc.uri}}
			r := httptest.NewRequest("GET", "/api/v1/cowork/artifact-download?"+query.Encode(), nil)
			r = r.WithContext(iam.WithPrincipal(r.Context(), tc.principal))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if body := w.Body.String(); w.Code != tc.status || !strings.Contains(body, tc.contains) {
				t.Fatalf("status=%d body=%s", w.Code, body)
			}
			if tc.status == 200 && !strings.Contains(w.Body.String(), `"expiresAt":"`) {
				t.Fatalf("missing expiresAt: %s", w.Body.String())
			}
		})
	}
}
