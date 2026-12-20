package agentshttp

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// triggerStore 返回一个已发布的编排 webhook，以及一个没有发布的编排 draft。
type triggerStore struct{ agentsservice.Store }

func (triggerStore) GetDefinition(_ context.Context, _, id string) (automation.Definition, error) {
	return automation.Definition{ID: id}, nil
}
func (triggerStore) LatestRevision(_ context.Context, _, id string) (automation.Revision, error) {
	switch id {
	case "webhook":
		return automation.Revision{Definition: automation.Definition{ID: id, Trigger: &automation.Trigger{Kind: automation.TriggerWebhook}}}, nil
	case "manual":
		return automation.Revision{Definition: automation.Definition{ID: id}}, nil
	}
	return automation.Revision{}, agentsservice.ErrNotFound
}

func serveTrigger(h Handler, p iam.Principal, query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/api/v1/cowork/flow-trigger-get?"+query, nil)
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// flow-trigger-get 向工作区成员返回 webhook 地址，写入成员可以取得签名密钥。
func TestFlowTriggerRoute(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{Store: triggerStore{}, Webhooks: agentsservice.FlowWebhooks{RootSecret: strings.Repeat("r", 32), BaseURL: "https://fusion.example/"}}}
	admin := iam.Principal{SubjectID: "admin", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceAdmin}}}
	url := `"webhookUrl":"https://fusion.example/hooks/cowork/flows/w/webhook"`
	for _, tc := range []struct {
		name      string
		principal iam.Principal
		query     string
		status    int
		contains  string
		secret    bool
	}{
		{"member", workspaceMember(), "workspaceId=w&definitionId=webhook", 200, url, true},
		{"viewer", iam.Principal{SubjectID: "viewer", Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}, "workspaceId=w&definitionId=webhook", 200, url, false},
		{"admin", admin, "workspaceId=w&definitionId=webhook", 200, url, true},
		{"manual", admin, "workspaceId=w&definitionId=manual", 200, `"kind":"manual"`, false},
		{"unpublished", admin, "workspaceId=w&definitionId=draft", 404, "cowork.not_found", false},
		{"other workspace", admin, "workspaceId=other&definitionId=webhook", 403, "cowork.forbidden", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serveTrigger(h, tc.principal, tc.query)
			body := w.Body.String()
			if w.Code != tc.status || !strings.Contains(body, tc.contains) || strings.Contains(body, `"secret"`) != tc.secret {
				t.Fatal(w.Code, body)
			}
		})
	}
}
