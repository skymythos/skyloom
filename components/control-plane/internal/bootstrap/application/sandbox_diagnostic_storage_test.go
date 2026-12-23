package application

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func diagnosticStorageSources(t *testing.T) (*knowledge.S3SourceObjectStore, *atomic.Int64) {
	t.Helper()
	deletes := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/private/org/diagnostic-executions/receipt/digest.json" {
			t.Error("unexpected source storage request", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		deletes.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	sources, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "private", AccessKey: "key", SecretKey: "secret", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	return sources, deletes
}

func TestDiagnosticStorageBodiesReuseSourceStoreRoundTrip(t *testing.T) {
	t.Parallel()
	body := []byte("private diagnostic body")
	digest := sha256.Sum256(body)
	var writes, reads atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/private/org/diagnostic-executions/receipt/digest.json" || r.Header.Get("Authorization") == "" {
			t.Error("unbound diagnostic object request", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("ETag", `"diagnostic-body"`)
		switch r.Method {
		case http.MethodPut:
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
			}
			if r.Header.Get("X-Amz-Meta-Sha256") != hex.EncodeToString(digest[:]) {
				t.Error("body digest not passed to source store")
			}
			writes.Add(1)
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Header().Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			reads.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Header().Set("Last-Modified", "Mon, 02 Jan 2006 15:04:05 GMT")
			if _, err := w.Write(body); err != nil {
				t.Error(err)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	sources, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{Endpoint: server.URL, Bucket: "private", AccessKey: "key", SecretKey: "secret", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	bodies := diagnosticSourceBodies{sources}
	key := "org/diagnostic-executions/receipt/digest.json"
	stored, err := bodies.Put(t.Context(), key, body, "application/json")
	if err != nil || stored != hex.EncodeToString(digest[:]) {
		t.Fatal("source store did not return original body digest", err)
	}
	raw, err := bodies.Get(t.Context(), key, int64(len(body)))
	if err != nil || string(raw) != string(body) || writes.Load() != 1 || reads.Load() != 1 {
		t.Fatalf("source body round trip failed: %q %v", raw, err)
	}
}

func TestDiagnosticStorageBodiesUseDedicatedDeleteNamespace(t *testing.T) {
	t.Parallel()
	sources, deletes := diagnosticStorageSources(t)
	bodies := diagnosticSourceBodies{sources}
	if _, err := bodies.Put(t.Context(), "outside", []byte("body"), "application/json"); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("Put did not retain source storage boundary: %v", err)
	}
	if _, err := bodies.Get(t.Context(), "outside", 1); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("Get did not retain source storage boundary: %v", err)
	}
	for _, key := range []string{"org/knowledge/report", "org/group-materials/input/raw"} {
		if err := bodies.Delete(t.Context(), key); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("diagnostic cleanup crossed namespace: %v", err)
		}
	}
	if err := bodies.Delete(t.Context(), "org/diagnostic-executions/receipt/digest.json"); err != nil || deletes.Load() != 1 {
		t.Fatalf("diagnostic cleanup not routed to existing source store: %v", err)
	}
}

func TestDiagnosticStorageMigratesPostgresAndBindsAuthorization(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	sources, _ := diagnosticStorageSources(t)
	f := foundation{stores: &infra{postgresPool: pool}}
	s := services{knowledge: knowledgeModule{sources: sources}}
	d := &appdiag.Service{}
	for range 2 {
		if err := configureDiagnosticCollection(f, s, d); err != nil {
			t.Fatal(err)
		}
	}
	if d.Executions == nil || d.Executions.Bodies == nil || d.Executions.Authorize == nil {
		t.Fatal("execution collection dependencies missing")
	}
	if _, ok := d.Executions.Repository.(*diagnosticexecution.PostgresRepository); !ok {
		t.Fatal("production collection does not use Postgres")
	}
	var exists bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('sandbox_diagnostic_receipts') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		t.Fatal("diagnostic migration did not run", err)
	}
	if err := d.Executions.Authorize(t.Context(), diagnosticexecution.Scope{}); err == nil {
		t.Fatal("production authorization defaulted to allow")
	}
}

func TestDiagnosticStorageRejectsMissingDependenciesAndMigrationFailure(t *testing.T) {
	t.Parallel()
	for _, f := range []foundation{{}, {stores: &infra{}}} {
		if err := configureDiagnosticCollection(f, services{}, &appdiag.Service{}); err == nil {
			t.Fatal("missing dependency accepted")
		}
	}
	sources, _ := diagnosticStorageSources(t)
	pool := lazyPool(t, "postgres://invalid:invalid@127.0.0.1:1/invalid?sslmode=disable&connect_timeout=1")
	f := foundation{stores: &infra{postgresPool: pool}}
	if err := configureDiagnosticCollection(f, services{}, &appdiag.Service{}); err == nil {
		t.Fatal("missing source store accepted")
	}
	s := services{knowledge: knowledgeModule{sources: sources}}
	if err := configureDiagnosticCollection(foundation{stores: &infra{}}, s, &appdiag.Service{}); err == nil {
		t.Fatal("missing Postgres pool accepted")
	}
	if err := configureDiagnosticCollection(f, s, nil); err == nil {
		t.Fatal("missing diagnostic service accepted")
	}
	d := &appdiag.Service{}
	if err := configureDiagnosticCollection(f, s, d); err == nil || d.Executions != nil {
		t.Fatal("failed migration attached an execution service", err)
	}
}
