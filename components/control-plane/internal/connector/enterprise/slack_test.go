package enterpriseconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSlackAuthorizationSeparatesLoginAndContentScopes(t *testing.T) {
	adapter, err := enterpriseconnector.NewSlackAdapter(enterpriseconnector.SlackConfig{ClientID: "client", ClientSecret: "secret", WorkspaceID: "T123", RedirectURL: "https://fusion.example/auth/enterprise/slack/callback"})
	if err != nil {
		t.Fatal(err)
	}
	login, err := adapter.AuthorizationURL(t.Context(), enterpriseconnector.AuthorizationRequest{Purpose: enterpriseconnector.PurposeLogin, State: "state", Nonce: "nonce", CodeChallenge: "challenge", RedirectURI: enterpriseconnector.SlackConfigPtr(adapter).RedirectURL})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(login)
	if parsed.Path != "/openid/connect/authorize" || parsed.Query().Get("scope") != "openid profile email" || parsed.Query().Get("team") != "T123" || parsed.Query().Get("nonce") != "nonce" {
		t.Fatalf("login URL=%s", login)
	}
	content, err := adapter.AuthorizationURL(t.Context(), enterpriseconnector.AuthorizationRequest{Purpose: enterpriseconnector.PurposeContentGrant, State: "state", CodeChallenge: "challenge", RedirectURI: enterpriseconnector.SlackConfigPtr(adapter).RedirectURL})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ = url.Parse(content)
	if parsed.Path != "/oauth/v2/authorize" || parsed.Query().Get("user_scope") != "files:read" || parsed.Query().Get("scope") != "" {
		t.Fatalf("content URL=%s", content)
	}
}

func TestSlackContentGrantRequiresConfiguredWorkspaceAndFetchesTextFile(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/oauth.v2.access":
			_ = request.ParseForm()
			if request.Form.Get("redirect_uri") != "https://fusion.example/login" {
				t.Errorf("token redirect_uri = %q", request.Form.Get("redirect_uri"))
			}
			if request.Form.Get("code") == "wrong-workspace" {
				_ = json.NewEncoder(writer).Encode(map[string]any{"ok": true, "team": map[string]string{"id": "T999"}, "authed_user": map[string]string{"access_token": "xoxp"}})
				return
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"ok": true, "team": map[string]string{"id": "T123"}, "authed_user": map[string]any{"access_token": "xoxp", "refresh_token": "refresh", "expires_in": 3600, "scope": "files:read"}})
		case "/files.info":
			if request.Header.Get("Authorization") != "Bearer xoxp" || request.URL.Query().Get("file") != "F12345678" {
				writer.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"ok": true, "file": map[string]any{"id": "F12345678", "name": "requirements.md", "title": "Requirements", "url_private_download": server.URL + "/download", "permalink": "https://acme.slack.com/files/U1/F12345678", "timestamp": 42}})
		case "/download":
			_, _ = writer.Write([]byte("# Requirements\n\nShip it."))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	adapter, err := enterpriseconnector.NewSlackAdapter(enterpriseconnector.SlackConfig{ClientID: "client", ClientSecret: "secret", WorkspaceID: "T123", RedirectURL: "https://fusion.example/login", APIBaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = adapter.ExchangeContentGrant(t.Context(), "wrong-workspace", "verifier"); err == nil {
		t.Fatal("workspace mismatch was accepted")
	}
	credential, err := adapter.ExchangeContentGrant(t.Context(), "code", "verifier")
	if err != nil || credential.TenantID != "T123" || credential.AccessToken != "xoxp" {
		t.Fatalf("credential=%#v err=%v", credential, err)
	}
	document, err := adapter.FetchDocument(context.Background(), credential, "https://acme.slack.com/files/U1/F12345678/requirements")
	if err != nil || document.Ref.ExternalDocumentID != "F12345678" || !strings.Contains(document.Markdown, "Ship it") {
		t.Fatalf("document=%#v err=%v", document, err)
	}
	if _, err = enterpriseconnector.SlackFileID("https://evilslack.com/files/U1/F12345678"); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("lookalike Slack host error=%v", err)
	}
}

func TestSlackAdapterBrowseResolveAndListTree(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files.list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"files": []map[string]any{
					{"id": "F12345678", "name": "spec.md", "title": "Spec", "mimetype": "text/markdown", "filetype": "markdown", "permalink": "https://acme.slack.com/files/U1/F12345678"},
					{"id": "F87654321", "name": "bin.zip", "title": "Archive", "mimetype": "application/zip", "filetype": "zip"},
				},
				"paging": map[string]int{"page": 1, "pages": 2},
			})
		case "/files.info":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "file": map[string]any{"id": "F12345678", "name": "spec.md", "title": "Spec", "mimetype": "text/markdown", "filetype": "markdown", "url_private_download": server.URL + "/download", "permalink": "https://acme.slack.com/files/U1/F12345678", "timestamp": 9}})
		case "/download":
			_, _ = w.Write([]byte("# Slack Spec"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	adapter, err := enterpriseconnector.NewSlackAdapter(enterpriseconnector.SlackConfig{ClientID: "c", ClientSecret: "s", WorkspaceID: "T123", RedirectURL: "https://fusion.example/cb", APIBaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	page, err := adapter.BrowseTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "xoxp"}, "", "")
	if err != nil || len(page.Nodes) != 2 || !page.Nodes[0].Selectable || page.Nodes[1].Selectable || page.NextCursor != "2" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	node, err := adapter.ResolveTreeLink(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "xoxp"}, "https://acme.slack.com/files/U1/F12345678/spec")
	if err != nil || node.ID != "file:F12345678" || !node.Selectable {
		t.Fatalf("node=%+v err=%v", node, err)
	}
	docs, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "xoxp"}, "file:F12345678")
	if err != nil || len(docs) != 1 || docs[0].ExternalID != "F12345678" {
		t.Fatalf("docs=%+v err=%v", docs, err)
	}
	content, err := adapter.FetchTreeDocument(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "xoxp"}, docs[0])
	if err != nil || string(content.Body) != "# Slack Spec" {
		t.Fatalf("content=%+v err=%v", content, err)
	}
}
