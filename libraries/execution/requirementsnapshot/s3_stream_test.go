package requirementsnapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
}

func newFakeS3(t *testing.T) (*S3Store, *fakeS3, *httptest.Server) {
	t.Helper()
	fake := &fakeS3{objects: map[string][]byte{}, types: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			fake.objects[r.URL.Path] = body
			fake.types[r.URL.Path] = r.Header.Get("Content-Type")
		case http.MethodGet:
			body, ok := fake.objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(body)
		}
	}))
	t.Cleanup(server.Close)
	store, err := NewS3Store(S3Config{Endpoint: server.URL, Bucket: "b", Prefix: "p", AccessKeyID: "ak", SecretAccessKey: "sk", UsePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	return store, fake, server
}

func TestPutFileComputesSHAAndRoundTrips(t *testing.T) {
	store, fake, _ := newFakeS3(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "in.txt")
	if err := os.WriteFile(source, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, size, err := store.PutFile(t.Context(), "a/b.txt", source, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte("hello"))
	if sum != hex.EncodeToString(want[:]) || size != 5 {
		t.Fatalf("sum=%s size=%d", sum, size)
	}
	if string(fake.objects["/b/p/a/b.txt"]) != "hello" || fake.types["/b/p/a/b.txt"] != "text/plain" {
		t.Fatalf("stored %v %v", fake.objects, fake.types)
	}
	dest := filepath.Join(dir, "out.txt")
	if err := store.GetFile(t.Context(), "a/b.txt", dest, 5); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestGetFileRejectsOversizeAndMissing(t *testing.T) {
	store, fake, _ := newFakeS3(t)
	fake.objects["/b/p/big"] = []byte("123456")
	dir := t.TempDir()
	dest := filepath.Join(dir, "big")
	if err := store.GetFile(t.Context(), "big", dest, 5); err == nil {
		t.Fatal("expected limit error")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("dest must not exist: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("temporary file left: %v", entries)
	}
	if err := store.GetFile(t.Context(), "nope", dest, 5); err == nil {
		t.Fatal("expected not found")
	}
}

func TestStreamRejectsInvalidInput(t *testing.T) {
	store, _, _ := newFakeS3(t)
	if _, _, err := store.PutFile(t.Context(), "/bad", "x", ""); err == nil {
		t.Fatal("expected invalid key")
	}
	if _, _, err := store.PutFile(t.Context(), "ok", filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected open error")
	}
	if err := store.GetFile(t.Context(), "ok", "", 1); err == nil {
		t.Fatal("expected invalid dest")
	}
	if _, err := store.PresignGet(t.Context(), "ok", 0); err == nil {
		t.Fatal("expected invalid ttl")
	}
	var nilStore *S3Store
	if _, err := nilStore.PresignGet(t.Context(), "ok", time.Minute); err == nil {
		t.Fatal("expected nil store error")
	}
}

func TestPresignGetUsesEndpointHost(t *testing.T) {
	store, fake, server := newFakeS3(t)
	fake.objects["/b/p/k"] = []byte("data")
	signed, err := store.PresignGet(t.Context(), "k", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(signed)
	endpoint, _ := url.Parse(server.URL)
	if parsed.Host != endpoint.Host || parsed.Path != "/b/p/k" || parsed.Query().Get("X-Amz-Signature") == "" {
		t.Fatalf("url=%s", signed)
	}
	response, err := http.Get(signed)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if body, _ := io.ReadAll(response.Body); string(body) != "data" {
		t.Fatalf("body %q", body)
	}
}
