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

func TestWeComAdapterLoginAndCrossCorpRejection(t *testing.T) {
	t.Parallel()
	var mode string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			if r.URL.Query().Get("corpid") != "wwcorp1" || r.URL.Query().Get("corpsecret") != "wc-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"errcode":0,"access_token":"wc-tok-1"}`)
		case "/cgi-bin/auth/getuserinfo":
			if r.URL.Query().Get("access_token") != "wc-tok-1" || r.URL.Query().Get("code") != "wc-code-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			switch mode {
			case "external":
				_, _ = io.WriteString(w, `{"errcode":0,"openid":"ext-open-1"}`)
			case "wrong_corp":
				_, _ = io.WriteString(w, `{"errcode":0,"corpid":"ww-other","userid":"lisi"}`)
			default:
				_, _ = io.WriteString(w, `{"errcode":0,"corpid":"wwcorp1","userid":"lisi","user_ticket":"tkt-1"}`)
			}
		case "/cgi-bin/user/get":
			if mode == "ticket_email" {
				_, _ = io.WriteString(w, `{"errcode":0,"name":"李四"}`)
				return
			}
			_, _ = io.WriteString(w, `{"errcode":0,"name":"李四","biz_mail":"lisi@corp.example"}`)
		case "/cgi-bin/auth/getuserdetail":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["user_ticket"] != "tkt-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"errcode":0,"biz_mail":"ticket@corp.example"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	adapter, err := NewWeComAdapter(WeComConfig{
		CorpID: "wwcorp1", AgentID: "1000002", Secret: "wc-secret",
		RedirectURL:  "https://fusion.example/auth/enterprise/wecom/callback",
		LoginBaseURL: "https://login.work.weixin.qq.com",
		APIBaseURL:   server.URL, HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	authURL, err := adapter.AuthorizationURL(context.Background(), AuthorizationRequest{
		Purpose: PurposeLogin, State: "st-wc", RedirectURI: adapter.RedirectURI(PurposeLogin),
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(authURL)
	if parsed.Host != "login.work.weixin.qq.com" || parsed.Path != "/wwlogin/sso/login" || parsed.Query().Get("appid") != "wwcorp1" || parsed.Query().Get("agentid") != "1000002" || parsed.Query().Get("login_type") != "CorpApp" {
		t.Fatalf("unexpected auth URL: %s", authURL)
	}
	if _, err := adapter.AuthorizationURL(context.Background(), AuthorizationRequest{
		Purpose: PurposeContentGrant, State: "st-wc-c", RedirectURI: adapter.RedirectURI(PurposeContentGrant),
	}); err != nil {
		t.Fatalf("expected content grant URL, got %v", err)
	}

	got, err := adapter.ExchangeLogin(context.Background(), "wc-code-1", "", "")
	if err != nil || got.Provider != "wecom" || got.ExternalTenantID != "wwcorp1" || got.Subject != "lisi" || got.DisplayName != "李四" || got.Email != "lisi@corp.example" {
		t.Fatalf("identity = %+v err=%v", got, err)
	}

	mode = "ticket_email"
	gotTicket, err := adapter.ExchangeLogin(context.Background(), "wc-code-1", "", "")
	if err != nil || gotTicket.Email != "ticket@corp.example" {
		t.Fatalf("ticket identity = %+v err=%v", gotTicket, err)
	}

	mode = "external"
	if _, err := adapter.ExchangeLogin(context.Background(), "wc-code-1", "", ""); !errors.Is(err, ErrAuthorization) {
		t.Fatalf("expected ErrAuthorization for external user, got %v", err)
	}
	mode = "wrong_corp"
	if _, err := adapter.ExchangeLogin(context.Background(), "wc-code-1", "", ""); !errors.Is(err, ErrAuthorization) {
		t.Fatalf("expected ErrAuthorization for wrong corp, got %v", err)
	}
}

func TestWeComAdapterContentGrantAndDocumentTree(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			_, _ = io.WriteString(w, `{"errcode":0,"access_token":"wc-app-tok"}`)
		case "/cgi-bin/auth/getuserinfo":
			_, _ = io.WriteString(w, `{"errcode":0,"corpid":"ww1","userid":"u-wc"}`)
		case "/cgi-bin/wedrive/space_list":
			_, _ = io.WriteString(w, `{"errcode":0,"spaceid_list":["sp-1"],"has_more":false}`)
		case "/cgi-bin/wedrive/file_list":
			_, _ = io.WriteString(w, `{"errcode":0,"has_more":false,"file_list":{"item":[{"fileid":"doc-1","file_name":"企微需求","file_type":3,"url":"https://doc.weixin.qq.com/doc/doc-1"}]}}`)
		case "/cgi-bin/wedoc/get_doc_base_info":
			_, _ = io.WriteString(w, `{"errcode":0,"doc_base_info":{"doc_name":"企微需求","modify_time":1700000000}}`)
		case "/cgi-bin/wedoc/document/get":
			_, _ = io.WriteString(w, `{"errcode":0,"document":{"main_story":{"body":{"contents":[{"paragraph":{"elements":[{"text":{"elements":[{"text_run":{"content":"企微文档正文"}}]}}]}}]}}}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	adapter, err := NewWeComAdapter(WeComConfig{
		CorpID: "ww1", AgentID: "1001", Secret: "sec",
		RedirectURL: "https://fusion.example/cb", APIBaseURL: server.URL, HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := adapter.ExchangeContentGrant(context.Background(), "code-wc", "")
	if err != nil || grant.Subject != "u-wc" || grant.RefreshToken != "wecom-user:u-wc" {
		t.Fatalf("grant=%+v err=%v", grant, err)
	}
	refreshed, err := adapter.RefreshContentGrant(context.Background(), grant.RefreshToken)
	if err != nil || refreshed.AccessToken != "wc-app-tok" || refreshed.Subject != "u-wc" {
		t.Fatalf("refreshed=%+v err=%v", refreshed, err)
	}
	spaces, err := adapter.BrowseTree(context.Background(), grant, "", "")
	if err != nil || len(spaces.Nodes) != 1 || spaces.Nodes[0].ID != "space:sp-1" {
		t.Fatalf("spaces=%+v err=%v", spaces, err)
	}
	files, err := adapter.BrowseTree(context.Background(), grant, "space:sp-1", "")
	if err != nil || len(files.Nodes) != 1 || files.Nodes[0].ID != "wedoc:doc-1" {
		t.Fatalf("files=%+v err=%v", files, err)
	}
	doc, err := adapter.FetchDocument(context.Background(), grant, "https://doc.weixin.qq.com/doc/doc-1")
	if err != nil || doc.Ref.Provider != "wecom" || doc.Title != "企微需求" || doc.Markdown != "企微文档正文" {
		t.Fatalf("doc=%+v err=%v", doc, err)
	}
	node, err := adapter.ResolveTreeLink(context.Background(), grant, "https://doc.weixin.qq.com/doc/doc-1")
	if err != nil || node.ID != "wedoc:doc-1" {
		t.Fatalf("node=%+v err=%v", node, err)
	}
	if _, err := adapter.FetchDocument(context.Background(), grant, "https://evil.example/doc/doc-1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for untrusted host, got %v", err)
	}
}
