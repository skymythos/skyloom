package enterpriseconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func sourceBrowserAdapter(t *testing.T) *enterpriseconnector.LarkAdapter {
	t.Helper()
	return treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/open-apis/wiki/v2/spaces":
			if r.URL.Query().Get("page_token") == "next-space" {
				_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"space_id":"space-b","name":"Delivery"}]}}`))
			} else {
				_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"space_id":"space-a","name":"Engineering"}],"has_more":true,"page_token":"next-space"}}`))
			}
		case "/open-apis/wiki/v2/spaces/space-a/nodes":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"node_token":"wik_folder","obj_type":"folder","title":"Handbook","has_child":true},{"node_token":"wik_modern","obj_token":"doc_modern","obj_type":"docx","title":"Design"},{"node_token":"wik_legacy","obj_token":"doc_legacy","obj_type":"doc","title":"Legacy","has_child":true}]}}`))
		case "/open-apis/wiki/v2/spaces/get_node":
			_, _ = w.Write([]byte(`{"code":0,"data":{"node":{"space_id":"space-a","node_token":"wik_modern","parent_node_token":"wik_folder","obj_type":"docx","obj_token":"doc_modern","title":"Design"}}}`))
		case "/open-apis/drive/v1/files":
			_, _ = w.Write([]byte(`{"code":0,"data":{"files":[{"token":"fld_child","name":"Specs","type":"folder"},{"token":"doc_modern","name":"Modern","type":"docx","url":"https://tenant.feishu.cn/docx/doc_modern"},{"token":"doc_legacy","name":"Legacy","type":"doc"}],"has_more":true,"next_page_token":"next-file"}}`))
		case "/open-apis/drive/v1/metas/batch_query":
			var body struct {
				Docs []struct {
					Token string `json:"doc_token"`
					Type  string `json:"doc_type"`
				} `json:"request_docs"`
				URLs bool `json:"with_url"`
			}
			if r.Method != http.MethodPost || !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
				t.Error("metadata request must be JSON POST")
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Docs) != 1 || body.Docs[0].Token != "fld_root" || body.Docs[0].Type != "folder" || !body.URLs {
				t.Errorf("metadata body=%+v err=%v", body, err)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"metas":[{"doc_token":"fld_root","doc_type":"folder","title":"Real folder","url":"https://tenant.feishu.cn/drive/folder/fld_root"}]}}`))
		case "/open-apis/docx/v1/documents/doc_modern":
			_, _ = w.Write([]byte(`{"code":0,"data":{"document":{"document_id":"doc_modern","title":"Real document","revision_id":9}}}`))
		default:
			http.NotFound(w, r)
		}
	})
}

func TestLarkSourceBrowserPaginatesRealWikiSpaces(t *testing.T) {
	adapter := sourceBrowserAdapter(t)
	grant := enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}
	page, err := adapter.BrowseTree(t.Context(), grant, "", "")
	if err != nil || len(page.Nodes) != 2 || page.Nodes[0].ID != "drive:" || page.Nodes[0].Selectable || page.Nodes[1].ID != "wiki:space-a" || page.Nodes[1].Name != "Engineering" || page.NextCursor != "next-space" {
		t.Fatalf("first page: %+v err=%v", page, err)
	}
	page, err = adapter.BrowseTree(t.Context(), grant, "", page.NextCursor)
	if err != nil || len(page.Nodes) != 1 || page.Nodes[0].ID != "wiki:space-b" || page.NextCursor != "" {
		t.Fatalf("next page: %+v err=%v", page, err)
	}
}

func TestLarkSourceBrowserShowsUnsupportedContentWithoutSelectingIt(t *testing.T) {
	adapter := sourceBrowserAdapter(t)
	for _, parent := range []string{"wiki:space-a", "drive:", "drive:fld_root"} {
		t.Run(parent, func(t *testing.T) {
			page, err := adapter.BrowseTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, parent, "")
			if err != nil || len(page.Nodes) != 3 {
				t.Fatalf("page=%+v err=%v", page, err)
			}
			if page.Nodes[0].Kind != "folder" || !page.Nodes[0].Selectable || !page.Nodes[0].HasChildren || !page.Nodes[1].Selectable || page.Nodes[2].Selectable || page.Nodes[2].UnsupportedReason == "" {
				t.Fatalf("selection capabilities=%+v", page.Nodes)
			}
		})
	}
}

func TestLarkSourceLinkResolutionUsesProviderIdentityAndNames(t *testing.T) {
	adapter := sourceBrowserAdapter(t)
	for _, tc := range []struct{ link, id, name, kind string }{
		{"https://tenant.feishu.cn/wiki/wik_modern", "wiki:space-a:wik_modern", "Design", "document"},
		{"https://tenant.feishu.cn/drive/folder/fld_root", "drive:fld_root", "Real folder", "folder"},
		{"https://tenant.feishu.cn/docx/doc_modern?from=share", "docx:doc_modern", "Real document", "document"},
	} {
		t.Run(tc.kind+tc.id, func(t *testing.T) {
			node, err := adapter.ResolveTreeLink(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, tc.link)
			if err != nil || node.ID != tc.id || node.Name != tc.name || node.Kind != tc.kind || !node.Selectable || node.URL == "" {
				t.Fatalf("resolved=%+v err=%v", node, err)
			}
		})
	}
}

func TestLarkSourceIdentifiersRejectAmbiguousAndUnsupportedLinks(t *testing.T) {
	var calls atomic.Int64
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.NotFound(w, r) })
	for _, raw := range []string{"https://attacker.test/docx/doc_modern", "https://user:password@tenant.feishu.cn/docx/doc_modern", "https://tenant.feishu.cn:444/docx/doc_modern", "https://tenant.feishu.cn/docs/doc_legacy", "https://tenant.feishu.cn/wiki/wik_root/extra", "wiki:space-a:wik_root:extra", "drive:../escape", "docx:"} {
		if _, err := enterpriseconnector.LarkTreeRootRef(raw); !errors.Is(err, enterpriseconnector.ErrInvalid) {
			t.Errorf("root %q err=%v", raw, err)
		}
	}
	for _, raw := range []string{"https://tenant.feishu.cn/docs/doc_legacy", "https://tenant.feishu.cn/docx/doc_modern?doc_token=doc_another"} {
		if _, _, err := enterpriseconnector.LarkDocumentRef(raw); !errors.Is(err, enterpriseconnector.ErrInvalid) {
			t.Errorf("document %q err=%v", raw, err)
		}
	}
	if _, err := adapter.BrowseTree(t.Context(), enterpriseconnector.GrantedCredential{}, "docx:doc_modern", ""); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Errorf("leaf browse err=%v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid source contacted provider")
	}
}

func TestLarkContentFailuresPreserveMeaningWithoutLeakingBodies(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		status         int
		want           error
	}{
		{"scope", `{"code":99991672,"msg":"fixture-secret-must-not-leak"}`, 400, enterpriseconnector.ErrScopeMissing},
		{"authorization", `{"code":1,"msg":"fixture-secret-must-not-leak"}`, 401, enterpriseconnector.ErrAuthorization},
		{"rate_limit", `{"code":99991400}`, 200, enterpriseconnector.ErrProviderUnavailable},
		{"dependency", `not json: fixture-secret-must-not-leak`, 503, enterpriseconnector.ErrProviderUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.response))
			})
			_, err := adapter.FetchDocument(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/docx/doc_modern")
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatalf("error=%v want=%v", err, tc.want)
			}
		})
	}
	err := enterpriseconnector.MapDocumentSyncError(fmt.Errorf("wrapped: %w", enterpriseconnector.ErrScopeMissing))
	if !errors.Is(err, documentsync.ErrAuthorization) || !errors.Is(err, enterpriseconnector.ErrScopeMissing) {
		t.Fatalf("scope cause lost: %v", err)
	}
}

func TestLarkContentThrottleHonorsCancellationBeforeHTTP(t *testing.T) {
	var calls atomic.Int64
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"code":0,"data":{"content":"# Document"}}`))
	})
	grant := enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}
	if _, err := adapter.FetchDocument(t.Context(), grant, "https://tenant.feishu.cn/docx/doc_modern"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := adapter.FetchDocument(ctx, grant, "https://tenant.feishu.cn/docx/doc_modern"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled throttle err=%v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("canceled content read reached HTTP")
	}
}

func TestLarkSourceNamesStayRealWhileRelativePathsAreSafe(t *testing.T) {
	node := enterpriseconnector.DriveSourceNode(enterpriseconnector.LarkDriveFile{Token: "doc_modern", Name: "Spec/API", Type: "docx"}, "drive:fld_root")
	if node.Name != "Spec/API" || node.Path != "Spec-API" {
		t.Fatalf("source name/path=%+v", node)
	}
}
