package e2bclient_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestTemplateBuildV2AndEnvdFilesRoundTrip(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	storedFiles := make(map[string][]byte)
	var startedFromImage string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/templates":
			writeJSON(t, w, http.StatusAccepted, e2bclient.TemplateBuildTicket{
				TemplateID: "tpl-v2-1",
				BuildID:    "bld-99",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v2/templates/tpl-v2-1/builds/bld-99":
			var req e2bclient.StartTemplateBuildRequest
			if err := decodeRequestJSON(r, &req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			startedFromImage = req.FromImage
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/templates/tpl-v2-1/builds/bld-99/status":
			writeJSON(t, w, http.StatusOK, e2bclient.TemplateBuildInfo{
				TemplateID: "tpl-v2-1",
				BuildID:    "bld-99",
				Status:     e2bclient.BuildStatusReady,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/files":
			if r.Header.Get("X-Access-Token") != "envd-tok" {
				writeJSON(t, w, http.StatusUnauthorized, map[string]string{"message": "bad token"})
				return
			}
			reader, err := r.MultipartReader()
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			part, err := reader.NextPart()
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, err := io.ReadAll(part)
			_ = part.Close()
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			mu.Lock()
			storedFiles[r.URL.Query().Get("path")] = data
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/files":
			if r.Header.Get("X-Access-Token") != "envd-tok" {
				writeJSON(t, w, http.StatusUnauthorized, map[string]string{"message": "bad token"})
				return
			}
			mu.Lock()
			data, ok := storedFiles[r.URL.Query().Get("path")]
			mu.Unlock()
			if !ok {
				writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "file missing"})
				return
			}
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:       srv.URL,
		Capabilities: e2bclient.Capabilities{SupportsTemplateBuildV2: true, IsolationRuntime: "firecracker"},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ticket, err := client.RequestTemplateBuild(t.Context(), e2bclient.TemplateBuildRequest{
		Alias:     "fusion-task-v1",
		FromImage: "registry.internal/fusion-runtime@sha256:abc",
		CPUCount:  4,
		MemoryMB:  4096,
	})
	if err != nil || ticket.TemplateID != "tpl-v2-1" {
		t.Fatalf("RequestTemplateBuild: ticket=%+v err=%v", ticket, err)
	}
	err = client.StartTemplateBuild(t.Context(), ticket, e2bclient.StartTemplateBuildRequest{
		FromImage: "registry.internal/fusion-runtime@sha256:abc",
	})
	if err != nil {
		t.Fatalf("StartTemplateBuild: %v", err)
	}
	mu.Lock()
	gotImage := startedFromImage
	mu.Unlock()
	if gotImage != "registry.internal/fusion-runtime@sha256:abc" {
		t.Fatalf("unexpected fromImage sent: %q", gotImage)
	}

	status, err := client.GetTemplateBuildStatus(t.Context(), ticket)
	if err != nil || status.Status != e2bclient.BuildStatusReady {
		t.Fatalf("GetTemplateBuildStatus: status=%+v err=%v", status, err)
	}

	target := e2bclient.EnvdTarget{DirectURL: srv.URL, EnvdAccessToken: "envd-tok"}
	payload := "package main\nfunc main() {}\n"
	if err := client.WriteFile(t.Context(), target, "/workspace/main.go", "fusion", strings.NewReader(payload)); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := client.ReadFile(t.Context(), target, "/workspace/main.go", "fusion")
	if err != nil || string(got) != payload {
		t.Fatalf("ReadFile mismatch: got=%q err=%v", string(got), err)
	}
	if _, err := client.ReadFile(t.Context(), target, "/workspace/missing.go", "fusion"); !errors.Is(err, e2bclient.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on missing file, got %v", err)
	}
}

func decodeRequestJSON(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	return jsonUnmarshalStrict(raw, dst)
}

func TestReadFileRejectsOversizedResponseAndExposesEnvdPort(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/files" {
			_, _ = w.Write([]byte(strings.Repeat("X", 32)))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	defaultClient, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient default: %v", err)
	}
	if defaultClient.EnvdPort() != e2bclient.DefaultEnvdPort {
		t.Fatalf("EnvdPort() = %d, want %d", defaultClient.EnvdPort(), e2bclient.DefaultEnvdPort)
	}

	boundedClient, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:           srv.URL,
		EnvdPort:         49999,
		MaxReadFileBytes: 16,
	})
	if err != nil {
		t.Fatalf("NewClient bounded: %v", err)
	}
	if boundedClient.EnvdPort() != 49999 {
		t.Fatalf("custom EnvdPort() = %d, want 49999", boundedClient.EnvdPort())
	}
	_, err = boundedClient.ReadFile(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, "/workspace/huge.bin", "")
	if !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for oversized ReadFile, got %v", err)
	}

	// ReadFileStream enforces the same byte cap and supports normal streaming reads.
	streamClient, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL, MaxReadFileBytes: 64})
	if err != nil {
		t.Fatalf("NewClient stream: %v", err)
	}
	rc, err := streamClient.ReadFileStream(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, "/workspace/ok.bin", "")
	if err != nil {
		t.Fatalf("ReadFileStream: %v", err)
	}
	gotStream, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || len(gotStream) != 32 {
		t.Fatalf("ReadFileStream read = len(%d) err=%v", len(gotStream), err)
	}
	overRC, err := boundedClient.ReadFileStream(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, "/workspace/huge.bin", "")
	if err != nil {
		t.Fatalf("ReadFileStream open over limit: %v", err)
	}
	_, readErr := io.ReadAll(overRC)
	_ = overRC.Close()
	if !errors.Is(readErr, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument reading oversized ReadFileStream, got %v", readErr)
	}
}
