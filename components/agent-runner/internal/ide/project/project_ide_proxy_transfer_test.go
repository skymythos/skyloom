package project

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProjectIDEPreviewForwardsPOSTAndFlushesStream(t *testing.T) {
	continueStream := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || string(body) != `{"message":"hello"}` {
			http.Error(w, "invalid POST", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-continueStream:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: second\n\n")
	}))
	defer upstream.Close()
	host := previewTestHost(t)
	port := previewTestPort(t, upstream)
	registration := fmt.Sprintf(`{"port":%d}`, port)
	if response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(registration)); response.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", response.Code, response.Body.String())
	}
	proxy := httptest.NewServer(host)
	defer proxy.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s%s/preview/%d/api/chat", proxy.URL, previewTestRoute("conversation-a"), port), strings.NewReader(`{"message":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		close(continueStream)
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	reader := bufio.NewReader(response.Body)
	first, err := reader.ReadString('\n')
	close(continueStream)
	if err != nil || first != "data: first\n" {
		t.Fatalf("first stream chunk: %q, %v", first, err)
	}
	remaining, err := io.ReadAll(reader)
	if err != nil || !strings.Contains(string(remaining), "data: second") {
		t.Fatalf("stream tail: %q, %v", remaining, err)
	}
}
