package knowledge_test

import (
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDiagnosticExecutionDeleteRestrictsNamespaceAndIsIdempotent(t *testing.T) {
	key := "org/diagnostic-executions/" + strings.Repeat("a", 64) + "/" + strings.Repeat("b", 64) + ".json"
	var deletes atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/private/"+key || r.Header.Get("Authorization") == "" {
			t.Error("unexpected diagnostic delete", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		deletes.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	store, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "private", AccessKey: "key", SecretKey: "secret", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "org/diagnostic-executions", "org/diagnostic-executions/", "org/diagnostic-executions-old/body", "org/knowledge/report", "org/group-materials/input/raw", "org/diagnostic-executions/../knowledge/report", "org/diagnostic-executions/./body", "org/diagnostic-executions//body", "org/diagnostic-executions/body/", "org/diagnostic-executions/body\\other", "org/diagnostic-executions/body\x00"} {
		if err := store.DeleteDiagnosticExecution(t.Context(), invalid); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("key %q: %v", invalid, err)
		}
	}
	for range 2 {
		if err := store.DeleteDiagnosticExecution(t.Context(), key); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Delete(t.Context(), key); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("group material cleanup may delete diagnostic bodies: %v", err)
	}
	if deletes.Load() != 2 {
		t.Fatalf("invalid keys reached S3: %d", deletes.Load())
	}
	var absent *knowledge.S3SourceObjectStore
	if err := absent.DeleteDiagnosticExecution(t.Context(), key); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestDiagnosticExecutionMemoryDeletePreservesOtherSources(t *testing.T) {
	store := knowledge.NewMemorySourceObjectStore()
	key := "org/diagnostic-executions/receipt/digest.json"
	knowledge.SourceStoreValues(store)[key] = []byte("diagnostic body")
	knowledge.SourceStoreValues(store)["org/knowledge/report"] = []byte("knowledge body")
	knowledge.SourceStoreValues(store)["org/group-materials/input/raw"] = []byte("group body")
	for _, invalid := range []string{"org/knowledge/report", "org/group-materials/input/raw", "org/diagnostic-executions/../knowledge/report"} {
		if err := store.DeleteDiagnosticExecution(t.Context(), invalid); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatal(invalid, err)
		}
	}
	for range 2 {
		if err := store.DeleteDiagnosticExecution(t.Context(), key); err != nil {
			t.Fatal(err)
		}
	}
	if len(knowledge.SourceStoreValues(store)) != 2 || string(knowledge.SourceStoreValues(store)["org/knowledge/report"]) != "knowledge body" || string(knowledge.SourceStoreValues(store)["org/group-materials/input/raw"]) != "group body" {
		t.Fatal("diagnostic cleanup removed unrelated sources")
	}
	var absent *knowledge.MemorySourceObjectStore
	if err := absent.DeleteDiagnosticExecution(t.Context(), key); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestDiagnosticExecutionDeletePropagatesStorageFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	store, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "private", AccessKey: "key", SecretKey: "secret", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDiagnosticExecution(t.Context(), "org/diagnostic-executions/receipt/digest.json"); err == nil {
		t.Fatal("S3 refusal silently accepted")
	}
}
