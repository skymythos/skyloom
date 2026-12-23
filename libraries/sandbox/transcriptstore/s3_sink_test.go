package transcriptstore_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestS3BlobSinkRoundTripAndPresign(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	objects := make(map[string]struct {
		body        []byte
		contentType string
	})
	var lifecycleQuery string
	var lifecycleBody string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Query().Has("lifecycle") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			mu.Lock()
			lifecycleQuery = r.URL.Path + "?" + r.URL.RawQuery
			lifecycleBody = string(body)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		objectPath := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			mu.Lock()
			objects[objectPath] = struct {
				body        []byte
				contentType string
			}{body: body, contentType: r.Header.Get("Content-Type")}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet, http.MethodHead:
			mu.Lock()
			item, ok := objects[objectPath]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", item.contentType)
			w.Header().Set("Content-Length", strconv.Itoa(len(item.body)))
			if r.Method == http.MethodGet {
				_, _ = w.Write(item.body)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	if _, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{}); !errors.Is(err, transcriptstore.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty config, got %v", err)
	}
	if _, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint: "ftp://bad", Bucket: "b", AccessKeyID: "ak", SecretAccessKey: "sk",
	}); !errors.Is(err, transcriptstore.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for non-http scheme, got %v", err)
	}

	sink, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint:        srv.URL,
		Bucket:          "fusion-logs",
		Prefix:          "env-prod",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3BlobSink: %v", err)
	}

	key := "runs/ws-1/2026-11-18/run-1/n1/attempt-1/epoch-1-seg-000000.journal.zst"
	if err := sink.PutSegment(t.Context(), key, []byte("zstd-bytes")); err != nil {
		t.Fatalf("PutSegment: %v", err)
	}
	if size, exists, err := sink.HeadObject(t.Context(), key); err != nil || !exists || size != 10 {
		t.Fatalf("HeadObject existing = size=%d exists=%v err=%v", size, exists, err)
	}
	if _, exists, err := sink.HeadObject(t.Context(), "missing/key"); err != nil || exists {
		t.Fatalf("HeadObject missing = exists=%v err=%v", exists, err)
	}

	rc, err := sink.GetSegment(t.Context(), key)
	if err != nil {
		t.Fatalf("GetSegment: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(got) != "zstd-bytes" {
		t.Fatalf("GetSegment body mismatch: got=%q err=%v", string(got), err)
	}

	mu.Lock()
	ct := objects["fusion-logs/env-prod/"+key].contentType
	mu.Unlock()
	if ct != "application/zstd" {
		t.Fatalf("expected content-type application/zstd, got %q", ct)
	}

	if _, err := sink.GetSegment(t.Context(), "runs/ws-1/missing.journal.zst"); !errors.Is(err, transcriptstore.ErrObjectNotFound) {
		t.Fatalf("expected ErrObjectNotFound on 404, got %v", err)
	}

	urlStr, err := sink.PresignArtifactPut(t.Context(), "artifacts/build.tar.zst", 1024, 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignArtifactPut: %v", err)
	}
	if !strings.Contains(urlStr, "fusion-logs/env-prod/artifacts/build.tar.zst") || !strings.Contains(urlStr, "X-Amz-Signature=") {
		t.Fatalf("unexpected presigned URL: %q", urlStr)
	}
	if _, err := sink.PresignArtifactPut(t.Context(), "../escape", 10, time.Minute); !errors.Is(err, transcriptstore.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument on invalid object key, got %v", err)
	}
	if _, err := sink.PresignArtifactPut(t.Context(), "ok", 10, 0); !errors.Is(err, transcriptstore.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument on zero ttl, got %v", err)
	}
	if err := sink.EnsureLifecycleRule(t.Context(), 0); err != nil {
		t.Fatalf("EnsureLifecycleRule(0): %v", err)
	}
	if err := sink.EnsureLifecycleRule(t.Context(), 30); err != nil {
		t.Fatalf("EnsureLifecycleRule(30): %v", err)
	}
	mu.Lock()
	gotQuery, gotLifecycle := lifecycleQuery, lifecycleBody
	mu.Unlock()
	if !strings.Contains(gotQuery, "fusion-logs?lifecycle") || !strings.Contains(gotLifecycle, "<Days>30</Days>") || !strings.Contains(gotLifecycle, "<Prefix>env-prod/</Prefix>") {
		t.Fatalf("unexpected lifecycle request query=%q body=%q", gotQuery, gotLifecycle)
	}
}

func TestS3BlobSinkEnsureLifecycleRulePreservesExistingRules(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var putBody string
	existingXML := `<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
  <Rule>
    <ID>existing-capability-assets</ID>
    <Filter><Prefix>capability/</Prefix></Filter>
    <Status>Enabled</Status>
    <Expiration><Days>90</Days></Expiration>
  </Rule>
  <Rule>
    <ID>fusion-managed-transcripts-expiration</ID>
    <Filter><Prefix>env-prod/</Prefix></Filter>
    <Status>Enabled</Status>
    <Expiration><Days>7</Days></Expiration>
  </Rule>
</LifecycleConfiguration>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("lifecycle") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(existingXML))
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			putBody = string(body)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	sink, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint:        srv.URL,
		Bucket:          "shared-bucket",
		Prefix:          "env-prod",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3BlobSink: %v", err)
	}
	if err := sink.EnsureLifecycleRule(t.Context(), 45); err != nil {
		t.Fatalf("EnsureLifecycleRule: %v", err)
	}
	mu.Lock()
	got := putBody
	mu.Unlock()
	if !strings.Contains(got, "<ID>existing-capability-assets</ID>") ||
		!strings.Contains(got, "<Prefix>capability/</Prefix>") ||
		!strings.Contains(got, "<Days>90</Days>") ||
		!strings.Contains(got, "<ID>fusion-managed-transcripts-expiration</ID>") ||
		!strings.Contains(got, "<Days>45</Days>") ||
		strings.Contains(got, "<Days>7</Days>") {
		t.Fatalf("expected existing rule preserved and managed rule updated to 45d, got:\n%s", got)
	}
}

func TestS3BlobSinkEnsureLifecycleRuleSkipsMatchingPut(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var putCalls int
	matchingXML := `<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
  <Rule>
    <ID>fusion-managed-transcripts-expiration</ID>
    <Filter><Prefix>env-prod/</Prefix></Filter>
    <Status>Enabled</Status>
    <Expiration><Days>45</Days></Expiration>
  </Rule>
</LifecycleConfiguration>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(matchingXML))
		case http.MethodPut:
			mu.Lock()
			putCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	sink, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint:        srv.URL,
		Bucket:          "shared-bucket",
		Prefix:          "env-prod",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3BlobSink: %v", err)
	}
	if err := sink.EnsureLifecycleRule(t.Context(), 45); err != nil {
		t.Fatalf("EnsureLifecycleRule: %v", err)
	}
	mu.Lock()
	gotPuts := putCalls
	mu.Unlock()
	if gotPuts != 0 {
		t.Fatalf("expected PutBucketLifecycleConfiguration to be skipped on exact match, got %d PUT calls", gotPuts)
	}
}
