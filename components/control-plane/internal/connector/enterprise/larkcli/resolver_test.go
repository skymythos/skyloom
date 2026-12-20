package larkcli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark/cliproxy"
)

type credentialFixture struct {
	valid     atomic.Bool
	callbacks atomic.Int32
	failure   atomic.Pointer[error]
}

func (f *credentialFixture) ListLarkCLIConnections(_ context.Context, p enterprise.Principal, workspace string) ([]enterprise.LarkCLIConnection, error) {
	if p.SubjectID != "user-a" || workspace != "workspace-a" {
		return nil, enterprise.ErrForbidden
	}
	return []enterprise.LarkCLIConnection{{ID: "conn-a", Provider: "lark", AppID: "app-a", ExternalSubject: "ou_a", ExternalTenantID: "tenant-a", GrantedScopes: []string{"im:message:readonly", "search:message", "im:message.reactions:read", "im:message.group_msg:get_as_user", "im:message.p2p_msg:get_as_user"}, Ready: f.valid.Load() && f.failure.Load() == nil, Active: f.valid.Load()}}, nil
}
func (f *credentialFixture) WithLarkCLICredential(ctx context.Context, p enterprise.Principal, q enterprise.LarkCLIRequest, use func(enterprise.LarkCLIAccess) error) error {
	if p.SubjectID != "user-a" || q.WorkspaceID != "workspace-a" || q.ConnectionID != "conn-a" || !f.valid.Load() {
		return enterprise.ErrForbidden
	}
	if failure := f.failure.Load(); failure != nil {
		return *failure
	}
	f.callbacks.Add(1)
	err := use(enterprise.LarkCLIAccess{Provider: "lark", AppID: "app-a", ExternalSubject: "ou_a", ExternalTenantID: "tenant-a", UserAccessToken: "fixture-uat-private"})
	if !f.valid.Load() {
		return enterprise.ErrConnectionRevoked
	}
	return err
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func resolverFixture(t *testing.T, transport http.RoundTripper) (*Resolver, *credentialFixture, iam.Principal) {
	t.Helper()
	var holder atomic.Pointer[clibroker.Registry]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { holder.Load().ServeHTTP(w, r) }))
	t.Cleanup(server.Close)
	registry, err := clibroker.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	holder.Store(registry)
	f := &credentialFixture{}
	f.valid.Store(true)
	p := iam.Principal{SubjectID: "user-a", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", OrganizationID: "org-a"}}}
	return &Resolver{Connector: f, Registry: registry, Client: cliproxy.NewClient(transport)}, f, p
}

func TestHTTPLeaseChecksLiveExecutionAndDiscardsRevokedResponse(t *testing.T) {
	var revoke func()
	upstream := atomic.Int32{}
	r, f, p := resolverFixture(t, transportFunc(func(req *http.Request) (*http.Response, error) {
		upstream.Add(1)
		if req.Header.Get("Authorization") != "Bearer fixture-uat-private" {
			t.Error("upstream did not receive current UAT")
		}
		if revoke != nil {
			revoke()
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"secret_document":"private-body"}}`))}, nil
	}))
	active := atomic.Bool{}
	active.Store(true)
	authorize := func(context.Context) error {
		if !active.Load() {
			return enterprise.ErrForbidden
		}
		return nil
	}
	connections, closeLease, err := r.Open(t.Context(), p, Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a"}, authorize)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	request := func() (int, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", connections[0].URL+"/open-apis/docx/v1/documents/doc-a", nil)
		req.Header.Set("Authorization", "Bearer "+connections[0].Token)
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	status, body := request()
	if status != 200 || !strings.Contains(body, "private-body") {
		t.Fatalf("valid response status=%d body=%s", status, body)
	}
	active.Store(false)
	status, _ = request()
	if status != 403 || upstream.Load() != 1 {
		t.Fatal("inactive execution reached upstream")
	}
	active.Store(true)
	revoke = func() { f.valid.Store(false) }
	status, body = request()
	if status != 403 || strings.Contains(body, "private-body") || strings.Contains(body, "fixture-uat-private") {
		t.Fatal("revoked response escaped buffering")
	}
}

func TestCLIDiscoveryDoesNotFallBackAcrossTenantOrServiceIdentity(t *testing.T) {
	r, f, p := resolverFixture(t, nil)
	scope := Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", Shared: true, GroupChatID: "oc-a", ProviderID: "feishu", ExternalTenantID: "tenant-a"}
	connections, closeLease, err := r.Open(t.Context(), p, scope, func(context.Context) error { return nil })
	if err != nil || len(connections) != 0 {
		t.Fatalf("cross-provider lease granted: %v", err)
	}
	closeLease()
	scope.ProviderID = "lark"
	scope.ExternalTenantID = "other-tenant"
	connections, closeLease, err = r.Open(t.Context(), p, scope, func(context.Context) error { return nil })
	if err != nil || len(connections) != 0 {
		t.Fatal("cross-tenant lease granted")
	}
	closeLease()
	p.Kind = iam.UserKindService
	if _, _, err = r.Open(t.Context(), p, scope, func(context.Context) error { return nil }); err == nil {
		t.Fatal("service acquired user grant")
	}
	p.Kind = ""
	f.valid.Store(false)
	scope.Shared = false
	connections, closeLease, err = r.Open(t.Context(), p, scope, func(context.Context) error { return nil })
	if err != nil || len(connections) != 0 {
		t.Fatal("unready grant exposed")
	}
	closeLease()
}

// 此用例执行真正的固定上游 CLI 二进制，HTTP fixture 仅替换供应商网络边界。
// 不连接真实租户，不创建账号，不以编译成功冒充 CLI->租约->UAT 的业务链路。
func TestOfficialCLIProcessThroughCurrentUserLease(t *testing.T) {
	binary := os.Getenv("FUSION_TEST_LARK_CLI")
	if binary == "" {
		t.Skip("set FUSION_TEST_LARK_CLI to built official wrapper")
	}
	calls := atomic.Int32{}
	r, _, p := resolverFixture(t, transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer fixture-uat-private" {
			t.Error("wrong UAT")
		}
		calls.Add(1)
		body := `{"code":0,"data":{"items":[{"message_id":"om-a","chat_id":"oc-a"}]}}`
		if req.URL.Path == "/open-apis/authen/v1/user_info" {
			body = `{"code":0,"data":{"open_id":"ou_a","tenant_key":"tenant-a","name":"User A"}}`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	connections, closeLease, err := r.Open(t.Context(), p, Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a"}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	encoded, _ := json.Marshal(connections)
	run := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), binary, "api", "GET", "/open-apis/im/v1/messages/om-a")
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "FUSION_LARK_CLI_CONNECTIONS="+string(encoded))
		return cmd.CombinedOutput()
	}
	out, err := run()
	if err != nil || !strings.Contains(string(out), "om-a") || strings.Contains(string(out), "fixture-uat-private") {
		t.Fatalf("official CLI failed err=%v output=%s", err, out)
	}
	before := calls.Load()
	closeLease()
	out, err = run()
	if err == nil || calls.Load() != before || strings.Contains(string(out), "om-a") {
		t.Fatal("closed lease allowed CLI request")
	}
}

func groupFixtureResponse(request *http.Request) *http.Response {
	body := `{"code":0,"data":{"items":[{"message_id":"om_a","chat_id":"oc_a","msg_type":"text","body":{"content":"{\"text\":\"weekly-fixture\"}"},"sender":{"id":"ou_a","id_type":"open_id","sender_type":"user"},"create_time":"1700000000000"}]}}`
	if strings.HasSuffix(request.URL.Path, "/search") {
		body = `{"code":0,"data":{"items":[{"meta_data":{"message_id":"om_a"}}],"has_more":false}}`
	}
	if request.URL.Path == "/open-apis/authen/v1/user_info" {
		body = `{"code":0,"data":{"open_id":"ou_a","tenant_key":"tenant-a","email":"private-email@example.test","mobile":"private-mobile"}}`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestOfficialCLISharedGroupSearchAndPrivacy(t *testing.T) {
	binary := os.Getenv("FUSION_TEST_LARK_CLI")
	if binary == "" {
		t.Skip("set FUSION_TEST_LARK_CLI to built official wrapper")
	}
	r, _, p := resolverFixture(t, transportFunc(func(request *http.Request) (*http.Response, error) { return groupFixtureResponse(request), nil }))
	connections, closeLease, err := r.Open(t.Context(), p, Scope{WorkspaceID: "workspace-a", ExecutionID: "turn-a", Shared: true, GroupChatID: "oc_a", ProviderID: "lark", ExternalTenantID: "tenant-a"}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeLease()
	encoded, _ := json.Marshal(connections)
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "FUSION_LARK_CLI_CONNECTIONS="+string(encoded))
		return cmd.CombinedOutput()
	}
	out, err := run("im", "+messages-search", "--query", "weekly", "--chat-id", "oc_a", "--no-reactions")
	if err != nil || !strings.Contains(string(out), "weekly-fixture") {
		t.Fatalf("group search err=%v output=%s", err, out)
	}
	out, err = run("api", "GET", "/open-apis/authen/v1/user_info")
	if err != nil || strings.Contains(string(out), "private-email") || strings.Contains(string(out), "private-mobile") {
		t.Fatalf("profile exposure err=%v output=%s", err, out)
	}
	if _, err = run("api", "GET", "/open-apis/docx/v1/documents/private-doc"); err == nil {
		t.Fatal("shared execution read private doc")
	}
}
