package identityhttp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// fakeTrackerRequirementSources 是 tracker 目录端口的测试实现，记录调用次数与
// 是否拿到认证身份。
type fakeTrackerRequirementSources struct {
	providers    []string
	err          error
	calls        int
	sawPrincipal bool
}

func (f *fakeTrackerRequirementSources) AvailableRequirementProviders(ctx context.Context) ([]string, error) {
	f.calls++
	_, f.sawPrincipal = iam.PrincipalFromContext(ctx)
	return f.providers, f.err
}

func requirementSourceIDs(body testEnvelope) []string {
	items, _ := body.Data.([]any)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.(map[string]any)["id"].(string))
	}
	return ids
}

func requirementSourceBuiltIn(body testEnvelope) map[string]bool {
	flags := map[string]bool{}
	for _, item := range body.Data.([]any) {
		value := item.(map[string]any)
		flags[value["id"].(string)] = value["builtIn"].(bool)
	}
	return flags
}

// AvailableRequirementSources 把环境变量白名单与 tracker 目录的 provider 合并成
// 去重列表：内置来源永远在前，linear/jira 被接受，未知 id 与大小写变体不会重复出现。
func TestAvailableRequirementSourcesExtendsTrackerProviders(t *testing.T) {
	sources := AvailableRequirementSources([]string{"lark", "lark", "unsupported", "linear", "JIRA", " markdown "})
	want := []string{"markdown", "git-issue", "lark", "linear", "jira"}
	if len(sources) != len(want) {
		t.Fatalf("sources = %#v", sources)
	}
	for index, source := range sources {
		if source.ID != want[index] || source.BuiltIn != (index < 2) {
			t.Fatalf("sources[%d] = %#v, want id %q", index, source, want[index])
		}
	}
	bare := AvailableRequirementSources(nil)
	if len(bare) != 2 || bare[0].ID != "markdown" || bare[1].ID != "git-issue" {
		t.Fatalf("built-in sources = %#v", bare)
	}
}

// 需求来源列表追加当前部署已启用的 tracker provider（linear），并与环境变量
// 白名单来源一起去重；workspaceId 只影响企业来源，不影响 tracker 目录。
func TestRequirementSourceListAppendsTrackerProviders(t *testing.T) {
	tracker := &fakeTrackerRequirementSources{providers: []string{"linear"}}
	handler := New(Config{RequirementSources: []string{"lark"}, TrackerRequirementSources: tracker, EnterpriseConnectors: fakeConnectors{}})
	member := iam.Principal{SubjectID: "member-1", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceMember}}}

	for _, target := range []string{
		"/api/v1/requirement-source/list-available",
		"/api/v1/requirement-source/list-available?workspaceId=workspace-a",
	} {
		body := assertEnvelope(t, serve(handler, http.MethodGet, target, "", member), http.StatusOK, "ok")
		if ids := requirementSourceIDs(body); len(ids) != 4 || ids[3] != "linear" {
			t.Fatalf("%s ids = %#v", target, ids)
		}
	}
	if tracker.calls != 2 || !tracker.sawPrincipal {
		t.Fatalf("tracker calls = %d, saw principal = %v", tracker.calls, tracker.sawPrincipal)
	}

	duplicated := New(Config{RequirementSources: []string{"lark", "linear"}, TrackerRequirementSources: &fakeTrackerRequirementSources{providers: []string{"LINEAR"}}})
	body := assertEnvelope(t, serve(duplicated, http.MethodGet, "/api/v1/requirement-source/list-available", "", member), http.StatusOK, "ok")
	if ids := requirementSourceIDs(body); len(ids) != 4 || ids[3] != "linear" {
		t.Fatalf("dedupe ids = %#v", ids)
	}
	builtIn := requirementSourceBuiltIn(body)
	if !builtIn["markdown"] || !builtIn["git-issue"] || builtIn["lark"] || builtIn["linear"] {
		t.Fatalf("builtIn flags = %#v", builtIn)
	}
}

// tracker 目录故障时只降级为不追加并返回 200，不能拖垮基础来源列表；未知 provider
// 也不会被回显。
func TestRequirementSourceListDegradesWhenTrackerIsUnavailable(t *testing.T) {
	member := iam.Principal{SubjectID: "member-1", WorkspaceIDs: []string{"workspace-a"}}
	broken := &fakeTrackerRequirementSources{err: errors.New("tracker store is unavailable")}
	handler := New(Config{RequirementSources: []string{"lark"}, TrackerRequirementSources: broken})
	body := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/requirement-source/list-available", "", member), http.StatusOK, "ok")
	if ids := requirementSourceIDs(body); len(ids) != 3 || broken.calls != 1 {
		t.Fatalf("degraded ids = %#v, calls = %d", ids, broken.calls)
	}

	unknown := New(Config{RequirementSources: []string{"lark"}, TrackerRequirementSources: &fakeTrackerRequirementSources{providers: []string{"github", "", "linear"}}})
	body = assertEnvelope(t, serve(unknown, http.MethodGet, "/api/v1/requirement-source/list-available", "", member), http.StatusOK, "ok")
	if ids := requirementSourceIDs(body); len(ids) != 4 || ids[3] != "linear" {
		t.Fatalf("unknown provider ids = %#v", ids)
	}

	plain := New(Config{RequirementSources: []string{"lark"}})
	body = assertEnvelope(t, serve(plain, http.MethodGet, "/api/v1/requirement-source/list-available", "", member), http.StatusOK, "ok")
	if ids := requirementSourceIDs(body); len(ids) != 3 {
		t.Fatalf("old behaviour ids = %#v", ids)
	}
}

// 认证与授权语义不变：未认证 401；跨工作区 403 且在越权检查之前不访问 tracker 目录。
func TestRequirementSourceListKeepsAuthorizationAndSkipsTrackerOnDenial(t *testing.T) {
	tracker := &fakeTrackerRequirementSources{providers: []string{"linear"}}
	handler := New(Config{RequirementSources: []string{"lark"}, TrackerRequirementSources: tracker})
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/requirement-source/list-available", "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	member := iam.Principal{SubjectID: "member-1", WorkspaceIDs: []string{"workspace-a"}}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/requirement-source/list-available?workspaceId=workspace-b", "", member), http.StatusForbidden, "auth.forbidden")
	if tracker.calls != 0 {
		t.Fatalf("tracker was queried before authorization: calls = %d", tracker.calls)
	}
}
