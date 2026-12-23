package enterpriseconnector_test

import (
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLarkDriveTreeRecursivelyListsDocuments(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer user-token" {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch request.URL.Query().Get("folder_token") {
		case "fld_root":
			_, _ = writer.Write([]byte(`{"code":0,"data":{"files":[{"token":"fld_child","name":"Specs","type":"folder"},{"token":"doc_root","name":"Root PRD","type":"docx","modified_time":"20"}],"has_more":false}}`))
		case "fld_child":
			_, _ = writer.Write([]byte(`{"code":0,"data":{"files":[{"token":"doc_child","name":"Child/API","type":"docx","modified_time":"21"},{"token":"sheet_skip","name":"Data","type":"sheet"}],"has_more":false}}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: "feishu", AppID: "app", AppSecret: "secret", APIBaseURL: server.URL, RedirectURL: "https://fusion.test/auth/enterprise/feishu/callback"})
	if err != nil {
		t.Fatal(err)
	}
	documents, checkpoint, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "user-token"}, "https://tenant.feishu.cn/drive/folder/fld_root")
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 2 || documents[0].ExternalID != "doc_root" || documents[0].Path != "root/Root PRD.md" || documents[1].ExternalID != "doc_child" || documents[1].Path != "root/Specs/Child-API.md" || checkpoint != "21" {
		t.Fatalf("documents=%#v checkpoint=%q", documents, checkpoint)
	}
}

func TestLarkWikiTreeResolvesSpaceAndListsChildren(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/open-apis/wiki/v2/spaces/get_node":
			_, _ = writer.Write([]byte(`{"code":0,"data":{"node":{"space_id":"space-a","node_token":"wik_root","obj_token":"doc_root","obj_type":"docx","title":"Architecture","has_child":true}}}`))
		case "/open-apis/wiki/v2/spaces/space-a/nodes":
			_, _ = writer.Write([]byte(`{"code":0,"data":{"items":[{"space_id":"space-a","node_token":"wik_child","obj_token":"doc_child","obj_type":"docx","parent_node_token":"wik_root","title":"ADR","has_child":false}],"has_more":false}}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: "lark", AppID: "app", AppSecret: "secret", APIBaseURL: server.URL, RedirectURL: "https://fusion.test/auth/enterprise/lark/callback"})
	if err != nil {
		t.Fatal(err)
	}
	documents, _, err := adapter.ListTree(t.Context(), enterpriseconnector.GrantedCredential{AccessToken: "user-token"}, "https://tenant.larksuite.com/wiki/wik_root")
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 2 || documents[0].ExternalID != "doc_root" || documents[0].Path != "root.md" || documents[1].ExternalID != "doc_child" || documents[1].Path != "root/ADR.md" {
		t.Fatalf("documents=%#v", documents)
	}
}

func TestLarkTreeRejectsNonLarkRoot(t *testing.T) {
	if _, err := enterpriseconnector.LarkTreeRootRef("https://example.test/drive/folder/fld_root"); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("root error=%v", err)
	}
}
