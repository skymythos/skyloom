package runtimesnapshot_test

import (
	"context"
	"encoding/json"
	"encoding/xml"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestS3StoreImplementsContentAddressedBlobAndCatalogWithPathStyle(t *testing.T) {
	t.Parallel()
	fixture := newS3Fixture(t)
	defer fixture.Close()
	store, err := runtimesnapshot.NewS3Store(context.Background(), runtimesnapshot.S3Config{
		Endpoint: fixture.URL, Bucket: "runtime-snapshots", Prefix: "tenant-a/runtime", Region: "us-east-1",
		AccessKeyID: "test-access", SecretAccessKey: "test-secret", UsePathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3Store() = %v", err)
	}
	content := []byte("content addressed runtime data")
	digest := runtimesnapshot.SHA256(content)
	if err := store.Put(context.Background(), digest, content); err != nil {
		t.Fatalf("Blob Put() = %v", err)
	}
	if fixture.stagingObjects() != 0 || !fixture.has("tenant-a/runtime/blobs/sha256/"+digest) {
		t.Fatalf("object keys after Put = %#v", fixture.keys())
	}
	if got, err := store.Get(context.Background(), digest); err != nil || string(got) != string(content) {
		t.Fatalf("Blob Get() = %q, %v", got, err)
	}
	if exists, err := store.Exists(context.Background(), digest); err != nil || !exists {
		t.Fatalf("Blob Exists() = %v, %v", exists, err)
	}
	if err := store.Delete(context.Background(), digest); err != nil {
		t.Fatalf("Blob Delete() = %v", err)
	}
	if exists, err := store.Exists(context.Background(), digest); err != nil || exists {
		t.Fatalf("Blob Exists after Delete() = %v, %v", exists, err)
	}

	record := runtimesnapshot.SnapshotRecord{ID: "snapshot/one", Status: runtimesnapshot.SnapshotReady, ManifestSHA256: strings.Repeat("a", 64), Manifest: runtimesnapshot.Manifest{Version: runtimesnapshot.ManifestVersion, TaskID: "task-1"}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	catalog := store.Catalog()
	if err := catalog.Put(context.Background(), record); err != nil {
		t.Fatalf("Catalog Put() = %v", err)
	}
	gotRecord, found, err := catalog.Get(context.Background(), record.ID)
	if err != nil || !found || gotRecord.ID != record.ID || gotRecord.Status != runtimesnapshot.SnapshotReady {
		t.Fatalf("Catalog Get() = %#v, %v, %v", gotRecord, found, err)
	}
	if err := catalog.SoftDelete(context.Background(), record.ID); err != nil {
		t.Fatalf("Catalog SoftDelete() = %v", err)
	}
	softDeleted, found, err := catalog.Get(context.Background(), record.ID)
	if err != nil || !found || softDeleted.Status != runtimesnapshot.SnapshotSoftDeleted {
		t.Fatalf("Catalog Get after soft delete = %#v, %v, %v", softDeleted, found, err)
	}
	listed, err := catalog.List(context.Background(), "task-1")
	if err != nil || len(listed) != 0 {
		t.Fatalf("Catalog List() after soft delete = %#v, %v", listed, err)
	}
	if fixture.authorizationCount() == 0 || !fixture.staticCredentialsObserved() || !fixture.pathStyleObserved() {
		t.Fatalf("fixture did not observe signed path-style static-credential requests: auth=%#v paths=%#v", fixture.authorizationsSeen(), fixture.paths())
	}
}

func TestS3StoreRejectsInvalidStaticConfiguration(t *testing.T) {
	t.Parallel()
	for _, config := range []runtimesnapshot.S3Config{
		{},
		{Endpoint: "http://127.0.0.1:9000", Bucket: "bucket", AccessKeyID: "key"},
		{Endpoint: "not a URL", Bucket: "bucket", AccessKeyID: "key", SecretAccessKey: "secret"},
	} {
		if _, err := runtimesnapshot.NewS3Store(context.Background(), config); err == nil {
			t.Fatalf("NewS3Store(%#v) succeeded", config)
		}
	}
}

func TestS3CatalogListsExactTaskByNewestAndExcludesSoftDeleted(t *testing.T) {
	t.Parallel()
	fixture := newS3Fixture(t)
	defer fixture.Close()
	store, err := runtimesnapshot.NewS3Store(context.Background(), runtimesnapshot.S3Config{Endpoint: fixture.URL, Bucket: "runtime-snapshots", Prefix: "tenant-a/runtime", AccessKeyID: "test-access", SecretAccessKey: "test-secret", UsePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	catalog := store.Catalog()
	newRecord := func(id, taskID string, at time.Time) runtimesnapshot.SnapshotRecord {
		return runtimesnapshot.SnapshotRecord{ID: id, Status: runtimesnapshot.SnapshotReady, Manifest: runtimesnapshot.Manifest{Version: runtimesnapshot.ManifestVersion, TaskID: taskID}, CreatedAt: at, UpdatedAt: at}
	}
	old := newRecord("old", "task-1", time.Date(2026, time.August, 10, 0, 0, 0, 0, time.UTC))
	newer := newRecord("new", "task-1", time.Date(2026, time.August, 11, 0, 0, 0, 0, time.UTC))
	deleted := newRecord("deleted", "task-1", time.Date(2026, time.August, 12, 0, 0, 0, 0, time.UTC))
	other := newRecord("other", "task-2", time.Date(2026, time.August, 13, 0, 0, 0, 0, time.UTC))
	for _, record := range []runtimesnapshot.SnapshotRecord{old, newer, deleted, other} {
		if err := catalog.Put(context.Background(), record); err != nil {
			t.Fatal(err)
		}
	}
	if err := catalog.SoftDelete(context.Background(), deleted.ID); err != nil {
		t.Fatal(err)
	}
	// A malformed foreign record under the task prefix must still be filtered by
	// the manifest TaskID; workspace authorization belongs above this catalog.
	foreign := newRecord("foreign", "task-2", time.Date(2026, time.August, 14, 0, 0, 0, 0, time.UTC))
	foreignJSON, err := json.Marshal(foreign)
	if err != nil {
		t.Fatal(err)
	}
	fixture.put(store.CatalogTaskKeyForTest("task-1", foreign.ID), foreignJSON)
	listed, err := catalog.List(context.Background(), "task-1")
	if err != nil || len(listed) != 2 || listed[0].ID != newer.ID || listed[1].ID != old.ID {
		t.Fatalf("Catalog List() = %#v, %v", listed, err)
	}
}

type s3Fixture struct {
	*httptest.Server
	mu             sync.Mutex
	objects        map[string][]byte
	requests       []string
	authorizations []string
}

func newS3Fixture(t *testing.T) *s3Fixture {
	t.Helper()
	fixture := &s3Fixture{objects: make(map[string][]byte)}
	fixture.Server = httptest.NewServer(http.HandlerFunc(fixture.handle))
	return fixture
}

func (fixture *s3Fixture) handle(writer http.ResponseWriter, request *http.Request) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	fixture.requests = append(fixture.requests, request.Method+" "+request.URL.EscapedPath())
	if request.Header.Get("Authorization") != "" {
		fixture.authorizations = append(fixture.authorizations, request.Header.Get("Authorization"))
	}
	parts := strings.Split(strings.TrimPrefix(request.URL.EscapedPath(), "/"), "/")
	if request.Method == http.MethodGet && request.URL.Query().Get("list-type") == "2" && len(parts) == 1 && parts[0] == "runtime-snapshots" {
		fixture.list(writer, request.URL.Query().Get("prefix"))
		return
	}
	if len(parts) < 2 || parts[0] != "runtime-snapshots" {
		http.Error(writer, "expected path-style bucket", http.StatusBadRequest)
		return
	}
	key := strings.Join(parts[1:], "/")
	switch request.Method {
	case http.MethodHead:
		content, found := fixture.objects[key]
		if !found {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		writer.Header().Set("Content-Length", strconv.Itoa(len(content)))
		writer.WriteHeader(http.StatusOK)
	case http.MethodGet:
		content, found := fixture.objects[key]
		if !found {
			writer.Header().Set("Content-Type", "application/xml")
			writer.WriteHeader(http.StatusNotFound)
			_, _ = writer.Write([]byte("<Error><Code>NoSuchKey</Code></Error>"))
			return
		}
		writer.Header().Set("Content-Length", strconv.Itoa(len(content)))
		_, _ = writer.Write(content)
	case http.MethodPut:
		if copySource := request.Header.Get("X-Amz-Copy-Source"); copySource != "" {
			copySource = strings.TrimPrefix(copySource, "/runtime-snapshots/")
			content, found := fixture.objects[copySource]
			if !found {
				writer.WriteHeader(http.StatusNotFound)
				return
			}
			fixture.objects[key] = append([]byte(nil), content...)
			writer.Header().Set("Content-Type", "application/xml")
			_, _ = writer.Write([]byte("<CopyObjectResult><ETag>etag</ETag></CopyObjectResult>"))
			return
		}
		content, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		fixture.objects[key] = content
		writer.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		delete(fixture.objects, key)
		writer.WriteHeader(http.StatusNoContent)
	default:
		http.Error(writer, "unsupported", http.StatusMethodNotAllowed)
	}
}

func (fixture *s3Fixture) list(writer http.ResponseWriter, prefix string) {
	type content struct {
		Key  string `xml:"Key"`
		Size int    `xml:"Size"`
	}
	type result struct {
		XMLName     xml.Name  `xml:"ListBucketResult"`
		Xmlns       string    `xml:"xmlns,attr"`
		Prefix      string    `xml:"Prefix"`
		KeyCount    int       `xml:"KeyCount"`
		MaxKeys     int       `xml:"MaxKeys"`
		IsTruncated bool      `xml:"IsTruncated"`
		Contents    []content `xml:"Contents"`
	}
	response := result{Xmlns: "http://s3.amazonaws.com/doc/2006-03-01/", Prefix: prefix, MaxKeys: 1000}
	for key, value := range fixture.objects {
		if strings.HasPrefix(key, prefix) {
			response.Contents = append(response.Contents, content{Key: key, Size: len(value)})
		}
	}
	response.KeyCount = len(response.Contents)
	writer.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(writer).Encode(response)
}

func (fixture *s3Fixture) has(key string) bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	_, found := fixture.objects[key]
	return found
}

func (fixture *s3Fixture) put(key string, content []byte) {
	fixture.mu.Lock()
	fixture.objects[key] = append([]byte(nil), content...)
	fixture.mu.Unlock()
}

func (fixture *s3Fixture) keys() []string {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	keys := make([]string, 0, len(fixture.objects))
	for key := range fixture.objects {
		keys = append(keys, key)
	}
	return keys
}

func (fixture *s3Fixture) stagingObjects() int {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	count := 0
	for key := range fixture.objects {
		if strings.Contains(key, "/staging/") {
			count++
		}
	}
	return count
}

func (fixture *s3Fixture) authorizationCount() int {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return len(fixture.authorizations)
}

func (fixture *s3Fixture) staticCredentialsObserved() bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, authorization := range fixture.authorizations {
		if strings.Contains(authorization, "Credential=test-access/") {
			return true
		}
	}
	return false
}

func (fixture *s3Fixture) authorizationsSeen() []string {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return append([]string(nil), fixture.authorizations...)
}

func (fixture *s3Fixture) pathStyleObserved() bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, request := range fixture.requests {
		if strings.Contains(request, " /runtime-snapshots/tenant-a/runtime/") {
			return true
		}
	}
	return false
}

func (fixture *s3Fixture) paths() []string {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return append([]string(nil), fixture.requests...)
}
