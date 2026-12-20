package developmentmetrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/platform/developmentmetrics"
)

func TestHandlerAuthMethodQueryAndSnapshot(t *testing.T) {
	runtime := &Runtime{}
	now := time.Unix(3000, 0).UTC()
	runtime.recordSample(sample{at: now, memoryBytes: 512, storageBytes: 2048}, true, 0.25, 2000)

	handler := Handler(runtime, "alice", 7)

	for _, test := range []struct {
		name   string
		method string
		path   string
		user   string
		gen    string
		want   int
	}{
		{"missing headers", http.MethodGet, contract.InternalPath, "", "", http.StatusForbidden},
		{"wrong user", http.MethodGet, contract.InternalPath, "bob", "7", http.StatusForbidden},
		{"wrong gen", http.MethodGet, contract.InternalPath, "alice", "8", http.StatusForbidden},
		{"wrong method", http.MethodPost, contract.InternalPath, "alice", "7", http.StatusMethodNotAllowed},
		{"unexpected query", http.MethodGet, contract.InternalPath + "?window=15m", "alice", "7", http.StatusBadRequest},
		{"wrong path", http.MethodGet, "/internal/v1/other", "alice", "7", http.StatusNotFound},
	} {
		req := httptest.NewRequest(test.method, test.path, nil)
		if test.user != "" {
			req.Header.Set("X-Forwarded-User", test.user)
		}
		if test.gen != "" {
			req.Header.Set("X-Fusion-Runtime-Generation", test.gen)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != test.want {
			t.Fatalf("%s: status = %d, want %d", test.name, rec.Code, test.want)
		}
	}

	req := httptest.NewRequest(http.MethodGet, contract.InternalPath, nil)
	req.Header.Set("X-Forwarded-User", "alice")
	req.Header.Set("X-Fusion-Runtime-Generation", "7")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var snap contract.RuntimeSnapshot
	if err := json.NewDecoder(rec.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.StorageUsedBytes != 2048 || len(snap.Points) != 1 || snap.Points[0].CPUUsedMillis != 500 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}
