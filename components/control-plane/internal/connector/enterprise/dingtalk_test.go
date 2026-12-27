package enterpriseconnector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestDingTalkAdapterLoginAndStaffResolution(t *testing.T) {
	t.Parallel()
	var crossCorp bool
	var noProfilePerm bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/userAccessToken":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["code"] != "auth-code-1" || body["clientId"] != "dt-app-key" || body["clientSecret"] != "dt-app-secret" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"accessToken":"user-tok-1"}`)
		case "/v1.0/contact/users/me":
			if r.Header.Get("x-acs-dingtalk-access-token") != "user-tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"unionId":"union-1","nick":"张钉钉","email":"fallback@example.com"}`)
		case "/v1.0/oauth2/accessToken":
			_, _ = io.WriteString(w, `{"accessToken":"app-tok-1"}`)
		case "/topapi/user/getbyunionid":
			if crossCorp {
				_, _ = io.WriteString(w, `{"errcode":60121,"errmsg":"not found"}`)
				return
			}
			_, _ = io.WriteString(w, `{"errcode":0,"result":{"userid":"staff-42"}}`)
		case "/topapi/v2/user/get":
			if noProfilePerm {
				_, _ = io.WriteString(w, `{"errcode":60011,"errmsg":"no permission"}`)
				return
			}
			_, _ = io.WriteString(w, `{"errcode":0,"result":{"name":"张三","org_email":"zhangsan@corp.example"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	adapter, err := NewDingTalkAdapter(DingTalkConfig{
		ClientID: "dt-app-key", ClientSecret: "dt-app-secret", CorpID: "dingcorp1",
		RedirectURL: "https://fusion.example/auth/enterprise/dingtalk/callback",
		AuthBaseURL: "https://login.dingtalk.com",
		APIBaseURL:  server.URL, OAPIBaseURL: server.URL, HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	authURL, err := adapter.AuthorizationURL(context.Background(), AuthorizationRequest{
		Purpose: PurposeLogin, State: "st-1", RedirectURI: adapter.RedirectURI(PurposeLogin),
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(authURL)
	if parsed.Host != "login.dingtalk.com" || parsed.Path != "/oauth2/auth" || parsed.Query().Get("client_id") != "dt-app-key" || parsed.Query().Get("state") != "st-1" {
		t.Fatalf("unexpected auth URL: %s", authURL)
	}
	contentURL, err := adapter.AuthorizationURL(context.Background(), AuthorizationRequest{
		Purpose: PurposeContentGrant, State: "st-c", RedirectURI: adapter.RedirectURI(PurposeContentGrant),
	})
	if err != nil {
		t.Fatalf("expected content grant URL, got %v", err)
	}
	if cp, _ := url.Parse(contentURL); cp.Query().Get("scope") != "openid corpid" {
		t.Fatalf("unexpected content grant URL: %s", contentURL)
	}

	got, err := adapter.ExchangeLogin(context.Background(), "auth-code-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "dingtalk" || got.ExternalTenantID != "dingcorp1" || got.Subject != "staff-42" || got.UnionID != "union-1" || got.DisplayName != "张三" || got.Email != "zhangsan@corp.example" {
		t.Fatalf("unexpected identity: %+v", got)
	}

	noProfilePerm = true
	gotFallback, err := adapter.ExchangeLogin(context.Background(), "auth-code-1", "", "")
	if err != nil || gotFallback.DisplayName != "张钉钉" || gotFallback.Email != "fallback@example.com" {
		t.Fatalf("fallback identity = %+v err=%v", gotFallback, err)
	}

	crossCorp = true
	if _, err := adapter.ExchangeLogin(context.Background(), "auth-code-1", "", ""); !errors.Is(err, ErrAuthorization) {
		t.Fatalf("expected ErrAuthorization for cross-corp user, got %v", err)
	}
}

func TestDingTalkAdapterContentGrantAndDocumentTree(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/userAccessToken":
			_, _ = io.WriteString(w, `{"accessToken":"u-tok","refreshToken":"r-tok","expireIn":7200}`)
		case "/v1.0/contact/users/me":
			_, _ = io.WriteString(w, `{"unionId":"union-doc-1"}`)
		case "/v1.0/doc/workspaces":
			_, _ = io.WriteString(w, `{"workspaces":[{"workspaceId":"ws-1","name":"研发知识库","url":"https://alidocs.dingtalk.com/i/spaces/ws-1"}]}`)
		case "/v1.0/doc/workspaces/ws-1/nodes":
			_, _ = io.WriteString(w, `{"nodes":[{"nodeId":"n-1","name":"需求文档","type":"DOC"}]}`)
		case "/v1.0/doc/nodes/n-1":
			_, _ = io.WriteString(w, `{"name":"需求文档","version":3,"url":"https://alidocs.dingtalk.com/i/nodes/n-1","markdown":"# 钉钉需求\n正文"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	adapter, err := NewDingTalkAdapter(DingTalkConfig{
		ClientID: "dt-k", ClientSecret: "dt-s", CorpID: "ding1",
		RedirectURL: "https://fusion.example/cb", APIBaseURL: server.URL, OAPIBaseURL: server.URL, HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := adapter.ExchangeContentGrant(context.Background(), "code-1", "")
	if err != nil || grant.Subject != "union-doc-1" || grant.RefreshToken != "r-tok" {
		t.Fatalf("grant=%+v err=%v", grant, err)
	}
	refreshed, err := adapter.RefreshContentGrant(context.Background(), grant.RefreshToken)
	if err != nil || refreshed.AccessToken != "u-tok" {
		t.Fatalf("refreshed=%+v err=%v", refreshed, err)
	}
	spaces, err := adapter.BrowseTree(context.Background(), grant, "", "")
	if err != nil || len(spaces.Nodes) != 1 || spaces.Nodes[0].ID != "ws:ws-1" {
		t.Fatalf("spaces=%+v err=%v", spaces, err)
	}
	children, err := adapter.BrowseTree(context.Background(), grant, "ws:ws-1", "")
	if err != nil || len(children.Nodes) != 1 || children.Nodes[0].ID != "dingtalk-doc:n-1" {
		t.Fatalf("children=%+v err=%v", children, err)
	}
	doc, err := adapter.FetchDocument(context.Background(), grant, "https://alidocs.dingtalk.com/i/nodes/n-1")
	if err != nil || doc.Ref.Provider != "dingtalk" || doc.Title != "需求文档" || doc.Markdown != "# 钉钉需求\n正文" {
		t.Fatalf("doc=%+v err=%v", doc, err)
	}
	node, err := adapter.ResolveTreeLink(context.Background(), grant, "https://alidocs.dingtalk.com/i/nodes/n-1")
	if err != nil || node.ID != "dingtalk-doc:n-1" {
		t.Fatalf("node=%+v err=%v", node, err)
	}
	if _, err := adapter.FetchDocument(context.Background(), grant, "https://evil.example/i/nodes/n-1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for untrusted host, got %v", err)
	}
}
