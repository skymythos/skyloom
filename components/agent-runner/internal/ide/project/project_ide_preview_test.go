package project

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func previewTestPort(t *testing.T, server *httptest.Server) int {
	t.Helper()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, textPort, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(textPort)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func previewTestHost(t *testing.T) *Host {
	t.Helper()
	root := filepath.Join(t.TempDir(), "project")
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(_ context.Context, workspaceID, conversationID, _ string) (string, error) {
		if workspaceID != "workspace" || (conversationID != "conversation-a" && conversationID != "conversation-b") {
			t.Fatalf("unexpected scope %s/%s", workspaceID, conversationID)
		}
		return root, nil
	}, &projectIDEFakeLauncher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	return host
}

func previewTestRoute(conversation string) string {
	return ProjectIDEPrefix + "workspace/conversations/" + conversation
}

func previewTestBase(conversation string, port int) string {
	return fmt.Sprintf("/__fusion_preview/workspaces/workspace/conversations/%s/ports/%d/", conversation, port)
}

func TestProjectIDEPreviewRegistrationContract(t *testing.T) {
	host := previewTestHost(t)
	status := projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-a")+"/status", nil)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"capabilities":["projectPreviewPathV1"]`) {
		t.Fatalf("status capability: %d %s", status.Code, status.Body.String())
	}
	for _, port := range []int{8081, 8082, 9090, 17681} {
		response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(fmt.Sprintf(`{"port":%d}`, port)))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("reserved port %d: %d", port, response.Code)
		}
	}
	for _, body := range []string{
		`{"port":3000,"pathMode":"preserve-base"}`,
		`{"port":3000,"pathMode":"unknown","basePath":"/__fusion_preview/workspaces/workspace/conversations/conversation-a/ports/3000/"}`,
		`{"port":3000,"pathMode":"strip-base","basePath":"/__fusion_preview/workspaces/workspace/conversations/conversation-b/ports/3000/"}`,
		`{"port":3000,"pathMode":"strip-base","basePath":"/__fusion_preview/workspaces/workspace/conversations/conversation-a/ports/3000"}`,
	} {
		response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(body))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid registration %s: %d", body, response.Code)
		}
	}
	for _, body := range []string{
		`{"port":3000}`,
		`{"port":3000,"pathMode":"preserve-base","basePath":"/__fusion_preview/workspaces/workspace/conversations/conversation-a/ports/3000/"}`,
	} {
		response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(body))
		if response.Code != http.StatusCreated {
			t.Fatalf("registration %s: %d %s", body, response.Code, response.Body.String())
		}
	}
}

func TestProjectIDEPreviewForwardsPathsAndIsolatesConversations(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" || request.Header.Get("X-Forwarded-User") != "" || request.Header.Get("X-Fusion-Runtime-Generation") != "" {
			http.Error(writer, "platform credential leaked", http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprintf(writer, "%s?%s", request.URL.EscapedPath(), request.URL.RawQuery)
	}))
	defer upstream.Close()
	port := previewTestPort(t, upstream)
	host := previewTestHost(t)
	baseA := previewTestBase("conversation-a", port)
	registration := fmt.Sprintf(`{"port":%d,"pathMode":"preserve-base","basePath":%q}`, port, baseA)
	response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(registration))
	if response.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", response.Code, response.Body.String())
	}
	resource := "/assets/%E4%B8%AD%E6%96%87%20file%2Fpart.js?name=a%2Fb&v=1"
	response = projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-a")+fmt.Sprintf("/preview/%d", port)+resource, nil)
	if response.Code != http.StatusOK || response.Body.String() != strings.TrimSuffix(baseA, "/")+resource {
		t.Fatalf("preserve path: %d %q", response.Code, response.Body.String())
	}
	response = projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-a")+fmt.Sprintf("/preview/%d/assets/%%2e%%2e/private", port), nil)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("encoded parent segment: %d %s", response.Code, response.Body.String())
	}
	response = projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-b")+fmt.Sprintf("/preview/%d", port)+resource, nil)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-conversation preview: %d %s", response.Code, response.Body.String())
	}
	registration = fmt.Sprintf(`{"port":%d}`, port)
	response = projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-b")+"/previews", []byte(registration))
	if response.Code != http.StatusCreated {
		t.Fatalf("legacy register: %d %s", response.Code, response.Body.String())
	}
	response = projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-b")+fmt.Sprintf("/preview/%d", port)+resource, nil)
	if response.Code != http.StatusOK || response.Body.String() != resource {
		t.Fatalf("strip path: %d %q", response.Code, response.Body.String())
	}
}

func TestProjectIDEPreviewWebSocketPreservesBase(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer connection.CloseNow()
		_ = connection.Write(request.Context(), websocket.MessageText, []byte(request.URL.EscapedPath()+"?"+request.URL.RawQuery))
	}))
	defer upstream.Close()
	port := previewTestPort(t, upstream)
	host := previewTestHost(t)
	base := previewTestBase("conversation-a", port)
	registration := fmt.Sprintf(`{"port":%d,"pathMode":"preserve-base","basePath":%q}`, port, base)
	if response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(registration)); response.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", response.Code, response.Body.String())
	}
	proxy := httptest.NewServer(host)
	defer proxy.Close()
	address := "ws" + strings.TrimPrefix(proxy.URL, "http") + previewTestRoute("conversation-a") + fmt.Sprintf("/preview/%d/hmr%%20socket?token=a%%2Fb", port)
	header := http.Header{"X-Forwarded-User": []string{"owner"}, "X-Fusion-Runtime-Generation": []string{"7"}}
	connection, _, err := websocket.Dial(t.Context(), address, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	_, message, err := connection.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if string(message) != base+"hmr%20socket?token=a%2Fb" {
		t.Fatalf("websocket path: %q", message)
	}
}
