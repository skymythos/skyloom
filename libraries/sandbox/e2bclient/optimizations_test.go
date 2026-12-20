package e2bclient_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestProcessStreamWaitIdempotent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/process.Process/Start" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeProcessFrames(t, w, []map[string]any{
			{"event": map[string]any{"start": map[string]any{"pid": 101}}},
			{"event": map[string]any{"data": map[string]any{"stdout": []byte("hello\n")}}},
			{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}},
		}, "")
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	stream, err := client.StartProcess(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{Cmd: "echo"},
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	defer stream.Close()

	for range stream.Events() {
	}
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = stream.Wait()
		}(i)
	}
	wg.Wait()
	for i, wErr := range errs {
		if wErr != nil {
			t.Fatalf("Wait()[%d] = %v, want nil", i, wErr)
		}
	}
}

func TestACPStdioConnPreservesEndErrorAndUnblocksCancel(t *testing.T) {
	t.Parallel()

	blockRead := make(chan struct{})
	defer close(blockRead)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			var req e2bclient.StartProcessRequest
			_ = decodeConnectFramedJSON(r.Body, &req)
			if req.Process.Cmd == "end-err" {
				writeProcessFrames(t, w, []map[string]any{
					{"event": map[string]any{"start": map[string]any{"pid": 77}}},
					{"event": map[string]any{"end": map[string]any{"exitCode": 2, "exited": true, "error": "boom-exit"}}},
				}, "")
				return
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			writeProcessFrames(t, w, []map[string]any{
				{"event": map[string]any{"start": map[string]any{"pid": 88}}},
			}, "")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-blockRead:
			}
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	target := e2bclient.EnvdTarget{DirectURL: srv.URL}

	// Case 1: End.Error is preserved cleanly on Wait() after Read drains to EOF.
	conn1, err := client.OpenACPStdioConn(t.Context(), target, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{Cmd: "end-err"},
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn end-err: %v", err)
	}
	buf := make([]byte, 256)
	_, _ = conn1.Read(buf)
	endEvt, waitErr := conn1.Wait()
	if waitErr == nil || !strings.Contains(waitErr.Error(), "boom-exit") || endEvt == nil || endEvt.Error != "boom-exit" {
		t.Fatalf("expected boom-exit error from Wait, got end=%+v err=%v", endEvt, waitErr)
	}
	_ = conn1.Close()

	// Case 2: Cancel context while Read is blocked unblocks immediately without Close hang.
	ctx2, cancel2 := context.WithCancel(t.Context())
	conn2, err := client.OpenACPStdioConn(ctx2, target, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{Cmd: "hang"},
	})
	if err != nil {
		t.Fatalf("OpenACPStdioConn hang: %v", err)
	}
	readDone := make(chan error, 1)
	go func() {
		_, rErr := conn2.Read(buf)
		readDone <- rErr
	}()
	time.Sleep(30 * time.Millisecond)
	cancel2()
	select {
	case rErr := <-readDone:
		if rErr == nil {
			t.Fatal("expected Read to return error on canceled context")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ACPStdioConn.Read hung after context cancellation")
	}
	_ = conn2.Close()
}

func TestClientListPaginationAndEnsureSandbox(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			tok := r.URL.Query().Get("nextToken")
			if tok == "" {
				w.Header().Set("X-Next-Token", "page-2")
				writeJSON(t, w, http.StatusOK, []e2bclient.SandboxInfo{{
					SandboxID: "sb-1",
					State:     e2bclient.StateRunning,
					Metadata:  map[string]string{"fusion.installation_id": "inst", "fusion.run_id": "run-other"},
				}})
				return
			}
			if tok == "page-2" {
				w.Header().Set("X-Next-Token", "page-3")
				writeJSON(t, w, http.StatusOK, []e2bclient.SandboxInfo{{
					SandboxID: "sb-2",
					State:     e2bclient.StateRunning,
					Metadata: map[string]string{
						"fusion.installation_id": "inst",
						"fusion.run_id":          "run-target",
						"fusion.incarnation":     "1",
					},
				}})
				return
			}
			// Also exercise loop-protection: repeating page-3 should stop cleanly.
			w.Header().Set("X-Next-Token", "page-3")
			writeJSON(t, w, http.StatusOK, []e2bclient.SandboxInfo{{SandboxID: "sb-3", State: e2bclient.StateRunning}})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sb-2/connect":
			writeJSON(t, w, http.StatusOK, e2bclient.Sandbox{SandboxID: "sb-2", TemplateID: "tpl"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	listed, err := client.List(t.Context(), nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("expected 3 paginated sandboxes, got %d (%+v)", len(listed), listed)
	}

	sb, reused, err := client.EnsureSandbox(t.Context(), e2bclient.IdempotencyKey{
		InstallationID:     "inst",
		RunID:              "run-target",
		SandboxIncarnation: 1,
	}, e2bclient.CreateRequest{TemplateID: "tpl"})
	if err != nil || !reused || sb.SandboxID != "sb-2" {
		t.Fatalf("EnsureSandbox = %+v reused=%v err=%v", sb, reused, err)
	}

	// Ensure repeated >20 page responses stop safely.
	var pageCalls int
	loopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pageCalls++
		w.Header().Set("X-Next-Token", "p-"+strconv.Itoa(pageCalls+1))
		_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{{SandboxID: "s-" + strconv.Itoa(pageCalls)}})
	}))
	defer loopSrv.Close()
	loopClient, _ := e2bclient.NewClient(e2bclient.Config{APIURL: loopSrv.URL})
	loopList, err := loopClient.List(t.Context(), nil)
	if err != nil {
		t.Fatalf("List loop bound: %v", err)
	}
	if len(loopList) > 20 {
		t.Fatalf("expected List capped at 20 pages, got %d items", len(loopList))
	}
}
