package browserpreview

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestDownloadsStayTemporaryAndImportUsesFreshWriteAdmission(t *testing.T) {
	directory := t.TempDir()
	var writable atomic.Bool
	writable.Store(true)
	var writes atomic.Int32
	sink := &downloadSink{directory: directory, pending: map[string]completedDownload{}, importer: func(_ context.Context, w, c, name, id string, content []byte) error {
		if !writable.Load() {
			return errors.New("closed thread")
		}
		if w != "w" || c != "c" || name != "browser-guid-1-report.txt" || id != "guid-1" || string(content) != "payload" {
			t.Error("wrong import binding")
		}
		writes.Add(1)
		return nil
	}}
	sink.errors.Store("")
	sink.bind("w", "c")
	sink.begin("guid-1", "report.txt")
	sink.bind("other", "conversation")
	if _, ok := sink.finish("guid-1", "inProgress"); ok {
		t.Fatal("incomplete download published")
	}
	job, ok := sink.finish("guid-1", "completed")
	if !ok {
		t.Fatal("completed event lost")
	}
	if err := os.WriteFile(directory+"/guid-1", []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sink.importOne(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	writable.Store(false)
	if err := sink.importOne(t.Context(), job); err == nil {
		t.Fatal("closed thread accepted import")
	}
	if writes.Load() != 1 {
		t.Fatal(writes.Load())
	}
	sink.begin("../../secret", "bad")
	if len(sink.pending) != 0 {
		t.Fatal("unsafe guid accepted")
	}
	sink.begin("guid-2", "../.env")
	if sink.pending["guid-2"].name != "browser-guid-2-download" {
		t.Fatal(sink.pending)
	}
	if _, ok := sink.finish("guid-2", "canceled"); ok {
		t.Fatal("canceled import")
	}
	oversized := directory + "/large"
	file, err := os.Create(oversized)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate((8 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if err := sink.importOne(t.Context(), completedDownload{guid: "large", binding: downloadBinding{"w", "c"}}); err == nil {
		t.Fatal("oversized import accepted")
	}
	if err := sink.importOne(t.Context(), completedDownload{guid: "guid-1"}); err == nil {
		t.Fatal("unbound import accepted")
	}
}
func TestDownloadEventsAndCancellation(t *testing.T) {
	directory := t.TempDir()
	imported := make(chan string, 1)
	sendEvents := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = connection.CloseNow() }()
		_, raw, err := connection.Read(r.Context())
		if err != nil {
			return
		}
		var request map[string]any
		_ = json.Unmarshal(raw, &request)
		params := request["params"].(map[string]any)
		if params["downloadPath"] != directory || params["behavior"] != "allowAndName" {
			t.Error("Chrome must download only into its temporary directory")
		}
		response, _ := json.Marshal(map[string]any{"id": request["id"], "result": map[string]any{}})
		_ = connection.Write(r.Context(), websocket.MessageText, response)
		<-sendEvents
		for _, event := range []map[string]any{
			{"method": "Browser.downloadWillBegin", "params": map[string]any{"guid": "guid-event", "suggestedFilename": "中文.txt"}},
			{"method": "Browser.downloadProgress", "params": map[string]any{"guid": "guid-event", "state": "completed"}},
		} {
			data, _ := json.Marshal(event)
			_ = connection.Write(r.Context(), websocket.MessageText, data)
		}
		_, _, _ = connection.Read(r.Context())
	}))
	defer server.Close()
	if err := os.WriteFile(directory+"/guid-event", []byte("download"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	sink, err := startDownloads(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), directory, func(_ context.Context, w, c, name, id string, content []byte) error { imported <- name; return nil })
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	// 配置事件发送前会话绑定必须存在；独立验证 read/worker 生命周期，缺绑定应报告导入失败。
	sink.bind("w", "c")
	close(sendEvents)
	select {
	case <-imported:
	case <-time.After(3 * time.Second):
		t.Fatal("download event was not imported")
	}
	cancel()
	sink.wait.Wait()
}
