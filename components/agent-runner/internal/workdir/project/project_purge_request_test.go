package project

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type purgeRequestStore struct {
	bindings []api.Conversation
	failures []error
	calls    int
}

func (s *purgeRequestStore) Binding(context.Context, string, string) (api.Conversation, error) {
	i := s.calls
	s.calls++
	return s.bindings[i], s.failures[i]
}

func (*purgeRequestStore) ProjectContext(context.Context, string, string) (api.ProjectContext, error) {
	return api.ProjectContext{}, nil
}

func TestProjectPurgeGateChecksBindingAgainAfterReadAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		bindings []api.Conversation
		failures []error
	}{
		{"changed", []api.Conversation{{ProjectID: "first"}, {ProjectID: "second"}}, []error{nil, nil}},
		{"already-purging", []api.Conversation{{}}, []error{conversations.ErrConflict}},
		{"purged-while-waiting", []api.Conversation{{ProjectID: "first"}, {}}, []error{nil, conversations.ErrConflict}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := &ProjectPurgeGate{}
			store := &purgeRequestStore{bindings: tc.bindings, failures: tc.failures}
			handler := gate.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("stale binding reached file handler") }), store)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("GET", "/fixture?workspaceId=workspace&conversationId=conversation", nil))
			if response.Code < 400 {
				t.Fatalf("stale binding accepted: %d", response.Code)
			}
		})
	}
}

func TestProjectPurgeGateRejectsMismatchedOrInvalidRequestScopes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/fixture?workspaceId=workspace&projectId=other&conversationId=conversation", ""},
		{"GET", "/fixture?workspaceId=workspace&projectId=../outside", ""},
		{"POST", "/fixture", "{"},
	} {
		store := &purgeRequestStore{bindings: []api.Conversation{{ProjectID: "project"}}, failures: []error{nil}}
		handler := (&ProjectPurgeGate{}).Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("invalid scope reached file handler") }), store)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if response.Code < 400 {
			t.Fatalf("invalid request accepted: %d", response.Code)
		}
	}
}

func TestProjectPurgeGateCanceledHTTPReaderAndBodyFailure(t *testing.T) {
	t.Parallel()
	gate := &ProjectPurgeGate{}
	release, err := gate.reserve(t.Context(), "workspace", "project")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request := httptest.NewRequest("GET", "/fixture?workspaceId=workspace&projectId=project", nil).WithContext(ctx)
	handler := gate.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("canceled reader reached file handler") }), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code < 400 {
		t.Fatal(response.Code)
	}
	request = httptest.NewRequest("POST", "/fixture", nil)
	request.Body = io.NopCloser(purgeFailingBody{})
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code < 400 {
		t.Fatal(response.Code)
	}
}

func TestProjectDirectoryResolverRejectsBindingChangedAfterFileAdmission(t *testing.T) {
	t.Parallel()
	ctx := context.WithValue(t.Context(), projectPurgeScopeKey{}, projectPurgeScope{workspace: "workspace", conversation: "conversation"})
	store := &purgeRequestStore{bindings: []api.Conversation{{ProjectID: "project"}}, failures: []error{nil}}
	if _, err := ProjectDirectoryResolverForStore(store, t.TempDir())(ctx, "workspace", "conversation", ""); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("new project binding bypassed conversation admission: %v", err)
	}
	if _, err := ProjectDirectoryResolverForStore(store, t.TempDir())(ctx, "workspace", "", "project"); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("project resolver bypassed conversation admission: %v", err)
	}
}

type purgeRequestThreadStore struct{ thread api.Thread }

func (s purgeRequestThreadStore) Thread(context.Context, string, string) (api.Thread, error) {
	return s.thread, nil
}

func TestProjectPurgeGateChecksDirectThreadRepositoryScope(t *testing.T) {
	t.Parallel()
	thread := api.Thread{ID: "thread", WorkspaceID: "workspace", ProjectID: "project", Kind: "execution"}
	handler := &sessionWorkspaceHandler{threads: purgeRequestThreadStore{thread: thread}}
	for _, project := range []string{"project", "other"} {
		ctx := context.WithValue(t.Context(), projectPurgeScopeKey{}, projectPurgeScope{workspace: "workspace", project: project})
		request := httptest.NewRequest("GET", "/fixture?workspaceId=workspace&conversationId=thread", nil).WithContext(ctx)
		_, found, err := handler.registeredThread(request)
		if !found || project == "project" && err != nil || project != "project" && !errors.Is(err, conversations.ErrConflict) {
			t.Fatalf("Thread crossed admission scope %s: found=%v err=%v", project, found, err)
		}
	}
	if err := verifyProjectFileScope(t.Context(), "workspace", "project", "thread"); err != nil {
		t.Fatalf("native resolver unexpectedly requires HTTP admission: %v", err)
	}
}

type purgeFailingBody struct{}

func (purgeFailingBody) Read([]byte) (int, error) { return 0, errors.New("body unavailable") }
