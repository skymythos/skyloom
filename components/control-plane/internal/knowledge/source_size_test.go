package knowledge_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSourceSizeMemoryStoreReturnsDigestAndRejectsCanceledOrMissingSource(t *testing.T) {
	store := knowledge.NewMemorySourceObjectStore()
	knowledge.SourceStoreValues(store)["org/example/knowledge/doc/empty"] = []byte{}
	size, digest, err := store.Stat(t.Context(), "org/example/knowledge/doc/empty")
	expected := sha256.Sum256(nil)
	if err != nil || size != 0 || digest != hex.EncodeToString(expected[:]) {
		t.Fatalf("size=%d digest=%s err=%v", size, digest, err)
	}
	if _, _, err = store.Stat(t.Context(), "org/example/missing"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("missing source err=%v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = store.Stat(ctx, "org/example/knowledge/doc/empty"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stat err=%v", err)
	}
	if _, _, err = (&knowledge.S3SourceObjectStore{}).Stat(t.Context(), "org/example/knowledge/doc/empty"); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("unconfigured store err=%v", err)
	}
	repository := knowledgetest.NewMemoryRepository()
	if err = repository.SetDocumentSourceBytes(ctx, knowledge.Document{}, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled backfill err=%v", err)
	}
	if err = repository.SetDocumentSourceBytes(t.Context(), knowledge.Document{}, -1); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("negative backfill err=%v", err)
	}
}

func TestSourceSizeHeadFailureOrMissingDigestIsNotReportedAsZero(t *testing.T) {
	var missing atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if missing.Load() {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Length", "7")
		w.Header().Set("Last-Modified", "Sun, 15 Nov 2026 00:00:00 GMT")
		w.WriteHeader(200)
	}))
	defer server.Close()
	store, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "knowledge", AccessKey: "local", SecretKey: "local", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.Stat(t.Context(), "org/org-a/knowledge/doc/source"); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("missing digest became zero: %v", err)
	}
	missing.Store(true)
	if _, _, err = store.Stat(t.Context(), "org/org-a/knowledge/doc/source"); !errors.Is(err, knowledge.ErrBackendUnavailable) {
		t.Fatalf("HEAD failure became zero: %v", err)
	}
}

func TestSourceSizeUsesPrivateS3HeadAndChecksImmutableDigest(t *testing.T) {
	var heads, gets atomic.Int32
	digest := sha256.Sum256([]byte("正文"))
	encoded := hex.EncodeToString(digest[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			gets.Add(1)
			w.WriteHeader(500)
			return
		}
		heads.Add(1)
		w.Header().Set("Content-Length", "6")
		w.Header().Set("X-Amz-Meta-Sha256", encoded)
		w.Header().Set("Last-Modified", "Sun, 15 Nov 2026 00:00:00 GMT")
		w.WriteHeader(200)
	}))
	defer server.Close()
	store, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "knowledge", AccessKey: "local", SecretKey: "local", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	backend, err := knowledge.NewLightRAGBackend(server.Client(), []byte("source-stat-assertion-key-at-least-32-bytes"), store)
	if err != nil {
		t.Fatal(err)
	}
	source := knowledge.BackendSource{ObjectKey: "org/org-a/knowledge/doc/source.md", SHA256: encoded, ContentType: "text/markdown"}
	size, err := backend.StatDocumentSource(t.Context(), knowledge.BackendTarget{OrganizationID: "org-a"}, source)
	if err != nil || size != 6 || heads.Load() != 1 || gets.Load() != 0 {
		t.Fatalf("size=%d HEAD=%d GET=%d err=%v", size, heads.Load(), gets.Load(), err)
	}
	if _, err = backend.StatDocumentSource(t.Context(), knowledge.BackendTarget{OrganizationID: "org-b"}, source); !errors.Is(err, knowledge.ErrForbidden) || heads.Load() != 1 {
		t.Fatalf("cross-org heads=%d err=%v", heads.Load(), err)
	}
	source.SHA256 = "different"
	if _, err = backend.StatDocumentSource(t.Context(), knowledge.BackendTarget{OrganizationID: "org-a"}, source); !errors.Is(err, knowledge.ErrConflict) {
		t.Fatalf("digest mismatch err=%v", err)
	}
}

func TestSourceSizeZeroAndConcurrentMetadataReplacement(t *testing.T) {
	f := newPlatformAdminFixture(t)
	base := f.base(t, "base", "team-a", knowledge.KnowledgeScopeWorkspace, knowledge.KnowledgeBaseActive)
	zero := f.article(t, base, "zero", "text/plain", nil, true)
	if zero.SourceBytes == nil || *zero.SourceBytes != 0 {
		t.Fatal("zero source was not represented")
	}
	unknown := f.article(t, base, "legacy", "text/plain", []byte("old"), false)
	current := unknown
	current.DraftRevision++
	current.DraftSource.ObjectKey += "-replacement"
	f.repository.SetDocumentRaw(current)
	if err := f.repository.SetDocumentSourceBytes(t.Context(), unknown, 3); err != nil {
		t.Fatal(err)
	}
	stored, _ := f.repository.GetDocument(t.Context(), current.ID)
	if stored.SourceBytes != nil {
		t.Fatal("old stat overwrote newer source")
	}
}
