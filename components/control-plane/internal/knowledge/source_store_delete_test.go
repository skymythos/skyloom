package knowledge_test

import (
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestMaterialCacheDeleteCannotRemoveKnowledgeSourcesAndIsIdempotent(t *testing.T) {
	var deletes atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/cache/org/group-materials/input/raw" || r.Header.Get("Authorization") == "" {
			t.Error("unexpected delete", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		deletes.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	s, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "cache", AccessKey: "key", SecretKey: "secret", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"org/knowledge/report", "org/group-materials/../report", ""} {
		if err := s.Delete(t.Context(), key); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatal(key, err)
		}
	}
	var absent *knowledge.S3SourceObjectStore
	if err := absent.Delete(t.Context(), "org/group-materials/input/raw"); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Delete(t.Context(), "org/group-materials/input/raw"); err != nil {
			t.Fatal(err)
		}
	}
	if deletes.Load() != 2 {
		t.Fatal("cleanup bypassed object store", deletes.Load())
	}
	memory := knowledge.NewMemorySourceObjectStore()
	knowledge.SourceStoreValues(memory)["org/group-materials/input/raw"] = []byte("private bytes")
	knowledge.SourceStoreValues(memory)["org/knowledge/report"] = []byte("published report")
	if err := memory.Delete(t.Context(), "org/knowledge/report"); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatal(err)
	}
	if err := memory.Delete(t.Context(), "org/group-materials/input/raw"); err != nil || len(knowledge.SourceStoreValues(memory)) != 1 {
		t.Fatal("wrong deletion scope", err)
	}
}
