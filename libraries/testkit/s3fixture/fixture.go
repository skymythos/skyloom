// Package s3fixture provides a hermetic, path-style S3-compatible endpoint
// for repository tests. It intentionally implements only the object requests
// used by Fusion's content-addressed stores.
package s3fixture

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const maxFixtureObjectBytes int64 = 64 << 20

type Fixture struct {
	*httptest.Server
	bucket         string
	mu             sync.Mutex
	objects        map[string][]byte
	requests       []string
	authorizations []string
}

func New(t testing.TB, bucket string) *Fixture {
	t.Helper()
	fixture := &Fixture{bucket: bucket, objects: make(map[string][]byte)}
	fixture.Server = httptest.NewServer(http.HandlerFunc(fixture.handle))
	t.Cleanup(fixture.Close)
	return fixture
}

func (fixture *Fixture) handle(writer http.ResponseWriter, request *http.Request) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	fixture.requests = append(fixture.requests, request.Method+" "+request.URL.EscapedPath())
	if authorization := request.Header.Get("Authorization"); authorization != "" {
		fixture.authorizations = append(fixture.authorizations, authorization)
	}
	parts := strings.Split(strings.TrimPrefix(request.URL.EscapedPath(), "/"), "/")
	if len(parts) < 2 || parts[0] != fixture.bucket {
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
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		writer.Header().Set("Content-Length", strconv.Itoa(len(content)))
		_, _ = writer.Write(content)
	case http.MethodPut:
		fixture.handlePut(writer, request, key)
	case http.MethodDelete:
		delete(fixture.objects, key)
		writer.WriteHeader(http.StatusNoContent)
	default:
		http.Error(writer, "unsupported", http.StatusMethodNotAllowed)
	}
}

func (fixture *Fixture) handlePut(writer http.ResponseWriter, request *http.Request, key string) {
	if copySource := request.Header.Get("X-Amz-Copy-Source"); copySource != "" {
		copySource = strings.TrimPrefix(copySource, "/"+fixture.bucket+"/")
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
	content, err := safeio.ReadAllLimit(request.Body, maxFixtureObjectBytes)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, safeio.ErrLimitExceeded) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(writer, err.Error(), status)
		return
	}
	fixture.objects[key] = content
	writer.WriteHeader(http.StatusOK)
}

func (fixture *Fixture) Put(key string, content []byte) {
	fixture.mu.Lock()
	fixture.objects[key] = append([]byte(nil), content...)
	fixture.mu.Unlock()
}

func (fixture *Fixture) Has(key string) bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	_, found := fixture.objects[key]
	return found
}

func (fixture *Fixture) StagingObjects() int {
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

func (fixture *Fixture) StaticCredentialsObserved(accessKeyID string) bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, authorization := range fixture.authorizations {
		if strings.Contains(authorization, "Credential="+accessKeyID+"/") {
			return true
		}
	}
	return false
}

func (fixture *Fixture) PathStyleObserved(prefix string) bool {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, request := range fixture.requests {
		if strings.Contains(request, " /"+fixture.bucket+"/"+strings.Trim(prefix, "/")+"/") {
			return true
		}
	}
	return false
}
