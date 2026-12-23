package enterpriseconnector_test

import (
	"fmt"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func treeTestAdapter(t *testing.T, handler http.HandlerFunc) *enterpriseconnector.LarkAdapter {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: "feishu", AppID: "app", AppSecret: "fixture-secret", APIBaseURL: server.URL, RedirectURL: "https://fusion.test/callback"})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func TestLarkSyncWikiRevisionTracksObjectEdits(t *testing.T) {
	var revision atomic.Int64
	revision.Store(100)
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"code":0,"data":{"node":{"space_id":"space-a","node_token":"wik_root","obj_token":"doc_root","obj_type":"docx","title":"Architecture","obj_edit_time":"%d"}}}`, revision.Load())
	})
	first, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/wiki/wik_root")
	if err != nil {
		t.Fatal(err)
	}
	revision.Store(101)
	second, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/wiki/wik_root")
	if err != nil || len(first) != 1 || len(second) != 1 || first[0].Revision == second[0].Revision {
		t.Fatalf("unchanged node identity hid a document edit: first=%+v second=%+v err=%v", first, second, err)
	}
}

func TestLarkSyncDriveCycleVisitsEachFolderOnce(t *testing.T) {
	var calls atomic.Int64
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 2 {
			http.Error(w, "revisited folder", http.StatusBadGateway)
			return
		}
		next := "fld_child"
		if r.URL.Query().Get("folder_token") == next {
			next = "fld_root"
		}
		_, _ = fmt.Fprintf(w, `{"code":0,"data":{"files":[{"token":%q,"name":"Folder","type":"folder"}],"has_more":false}}`, next)
	})
	documents, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/drive/folder/fld_root")
	if err != nil || len(documents) != 0 || calls.Load() != 2 {
		t.Fatalf("directory cycle: documents=%+v calls=%d err=%v", documents, calls.Load(), err)
	}
}

func TestLarkSyncDrivePaginationDetectsTokenCycle(t *testing.T) {
	var calls atomic.Int64
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 3 {
			http.Error(w, "pagination repeated", http.StatusBadGateway)
			return
		}
		next := "page-a"
		if r.URL.Query().Get("page_token") == next {
			next = "page-b"
		}
		_, _ = fmt.Fprintf(w, `{"code":0,"data":{"files":[],"next_page_token":%q,"has_more":true}}`, next)
	})
	_, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/drive/folder/fld_root")
	if err == nil || calls.Load() != 3 {
		t.Fatalf("pagination cycle: calls=%d err=%v", calls.Load(), err)
	}
}

func TestLarkSyncWikiDeduplicatesShortcuts(t *testing.T) {
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/wiki/v2/spaces/get_node" {
			_, _ = w.Write([]byte(`{"code":0,"data":{"node":{"space_id":"space-a","node_token":"wik_root","obj_type":"folder","title":"Root","has_child":true}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"node_token":"wik_origin","obj_token":"doc_shared","obj_type":"docx","title":"Original","obj_edit_time":"100"},{"node_token":"wik_shortcut","obj_token":"doc_shared","obj_type":"docx","title":"Shortcut","obj_edit_time":"100"}],"has_more":false}}`))
	})
	documents, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/wiki/wik_root")
	if err != nil || len(documents) != 1 || documents[0].ExternalID != "doc_shared" {
		t.Fatalf("one object referenced by two nodes: documents=%+v err=%v", documents, err)
	}
}

func TestLarkSyncSkipsUnsupportedLegacyDocuments(t *testing.T) {
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"files":[{"token":"doc_legacy","name":"Old document","type":"doc"},{"token":"doc_modern","name":"Modern document","type":"docx","modified_time":"100"}],"has_more":false}}`))
	})
	documents, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/drive/folder/fld_root")
	if err != nil || len(documents) != 1 || documents[0].ExternalID != "doc_modern" {
		t.Fatalf("legacy document cannot be fetched with doc_type=docx: documents=%+v err=%v", documents, err)
	}
}

func TestLarkSyncListsSingleDocxSource(t *testing.T) {
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-apis/docx/v1/documents/doc_single" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"document":{"document_id":"doc_single","title":"Single PRD","revision_id":7}}}`))
	})
	documents, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}, "https://tenant.feishu.cn/docx/doc_single")
	if err != nil || len(documents) != 1 || documents[0].Name != "Single PRD" || documents[0].Revision != "7" {
		t.Fatalf("single document: documents=%+v err=%v", documents, err)
	}
}

func TestLarkSyncStructuredSelectionsFetchWithoutInventingSourceURL(t *testing.T) {
	adapter := treeTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/wiki/v2/spaces/space-a/nodes":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"node_token":"wik_modern","obj_token":"doc_modern","obj_type":"docx","title":"Real document","obj_edit_time":"100"}]}}`))
		case "/open-apis/drive/v1/files":
			_, _ = w.Write([]byte(`{"code":0,"data":{"files":[{"token":"doc_modern","name":"Real document","type":"docx","modified_time":"100"}]}}`))
		case "/open-apis/docx/v1/documents/doc_modern":
			_, _ = w.Write([]byte(`{"code":0,"data":{"document":{"document_id":"doc_modern","title":"Real document","revision_id":100}}}`))
		case "/open-apis/docs/v1/content":
			if r.URL.Query().Get("doc_token") != "doc_modern" {
				t.Error("fetch did not use provider object identity")
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"content":"# Real content"}}`))
		default:
			http.NotFound(w, r)
		}
	})
	grant := enterpriseconnector.GrantedCredential{AccessToken: "fixture-token"}
	for _, source := range []string{"wiki:space-a", "drive:fld_root", "docx:doc_modern"} {
		documents, _, err := adapter.ListTree(t.Context(), grant, source)
		if err != nil || len(documents) != 1 || documents[0].CanonicalURL != "" {
			t.Fatalf("source=%q documents=%+v err=%v", source, documents, err)
		}
		content, err := adapter.FetchTreeDocument(t.Context(), grant, documents[0])
		if err != nil || string(content.Body) != "# Real content" {
			t.Fatalf("source=%q content=%+v err=%v", source, content, err)
		}
	}
}
