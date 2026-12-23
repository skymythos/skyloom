package connectorbroker

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMCPHandlerListsAndReadsOnlyDelegatedSources(t *testing.T) {
	now := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	documents := &fakeDocuments{grant: Grant{ConnectionID: "connection-1", Provider: "lark", Revision: 3}, doc: ExternalDocument{Provider: "lark", ExternalDocumentID: "doc-1", CanonicalURL: "https://example.larkoffice.com/docx/doc-1", ExternalRevision: "v1", Title: "PRD", Markdown: "# requirement"}}
	broker, _ := New(Config{Repository: NewMemoryRepository(), Documents: documents, Access: fakeAccess{}, TokenKey: []byte("0123456789abcdef0123456789abcdef"), Now: func() time.Time { return now }})
	delegation, _ := broker.Delegate(t.Context(), DelegateRequest{TaskID: "task-1", UserID: "user-1", OrganizationID: "org-1", WorkspaceID: "workspace-1", Sources: []Source{{Provider: "lark", URL: "https://example.larkoffice.com/docx/doc-1"}}})

	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "requirement_read", "arguments": map[string]any{"sourceId": delegation.Sources[0].ID}}}
	body, _ := json.Marshal(payload)
	request := httptest.NewRequest(http.MethodPost, "/internal/enterprise-docs/mcp", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+delegation.Token)
	response := httptest.NewRecorder()
	broker.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte("# requirement")) || bytes.Contains(response.Body.Bytes(), []byte("connection-1")) {
		t.Fatalf("MCP response = %d %s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost, "/internal/enterprise-docs/mcp", bytes.NewReader(body))
	response = httptest.NewRecorder()
	broker.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d", response.Code)
	}
}
