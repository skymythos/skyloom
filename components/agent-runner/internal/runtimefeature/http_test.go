package runtimefeature

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFeatureHTTPRequiresExactOwnerAndGeneration(t *testing.T) {
	t.Parallel()
	m := openFake(t, t.TempDir(), newFakeDriver())
	handler := Handler(m, "owner", 7)
	for _, test := range []struct {
		owner, generation string
		want              int
	}{
		{"owner", "7", 200}, {"other", "7", 403}, {"owner", "6", 403}, {"owner", "0", 403}, {"owner", "", 403},
	} {
		r := httptest.NewRequest(http.MethodGet, Prefix, nil)
		r.Header.Set("X-Forwarded-User", test.owner)
		r.Header.Set("X-Fusion-Runtime-Generation", test.generation)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.want {
			t.Fatalf("%+v => %d", test, w.Code)
		}
	}
}

func TestFeatureHTTPRejectsArbitraryDownloadsAndConflicts(t *testing.T) {
	t.Parallel()
	m := openFake(t, t.TempDir(), newFakeDriver())
	handler := Handler(m, "owner", 7)
	for _, test := range []struct {
		body string
		want int
	}{
		{`{"action":"enable","operationId":"a","expectedRevision":1,"url":"https://untrusted.invalid"}`, 400},
		{`{"action":"enable","operationId":"a","expectedRevision":1} {}`, 400},
		{`{"action":"start","operationId":"a","expectedRevision":1}`, 409},
		{`{"action":"stop","operationId":"a","expectedRevision":1}`, 200},
		{`{"action":"enable","operationId":"b","expectedRevision":1}`, 409},
	} {
		r := httptest.NewRequest(http.MethodPost, Prefix, strings.NewReader(test.body))
		r.Header.Set("X-Forwarded-User", "owner")
		r.Header.Set("X-Fusion-Runtime-Generation", "7")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.want {
			t.Fatalf("%s => %d %s", test.body, w.Code, w.Body.String())
		}
	}
}

func TestFeatureHTTPFailureBoundaries(t *testing.T) {
	t.Parallel()
	manager := openFake(t, t.TempDir(), newFakeDriver())
	for _, test := range []struct {
		manager            *Manager
		method, path, body string
		want               int
	}{
		{nil, http.MethodGet, Prefix, "", 503},
		{manager, http.MethodGet, Prefix + "/other", "", 404},
		{manager, http.MethodDelete, Prefix, "", 405},
		{manager, http.MethodPost, Prefix, `{"action":"execute","operationId":"a","expectedRevision":1}`, 400},
	} {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("X-Forwarded-User", "owner")
		request.Header.Set("X-Fusion-Runtime-Generation", "7")
		writer := httptest.NewRecorder()
		Handler(test.manager, "owner", 7).ServeHTTP(writer, request)
		if writer.Code != test.want {
			t.Fatalf("%s %s => %d", test.method, test.path, writer.Code)
		}
	}
	manager.Close()
	writer := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, Prefix, strings.NewReader(`{"action":"stop","operationId":"closed","expectedRevision":1}`))
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	Handler(manager, "owner", 7).ServeHTTP(writer, request)
	if writer.Code != 503 {
		t.Fatal("closed service reported success")
	}
}
