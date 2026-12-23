package taskruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

func TestRoutesCoverMigrationMatrixSlice(t *testing.T) {
	handler := New(Services{})
	want := map[string]string{
		"/api/v1/chat/conversation-page":              "GET",
		"/api/v1/chat/event-history":                  "GET",
		"/api/v1/chat/main-input-send":                "POST",
		"/api/v1/chat/main-input-stop":                "POST",
		"/api/v1/work/material-decision":              "POST",
		"/api/v1/chat/project-repository-association": "POST",
		"/api/v1/chat/project-threads":                "GET", "/api/v1/chat/project-thread": "GET",
		"/api/v1/chat/project-thread-create": "POST", "/api/v1/chat/project-thread-review": "POST",
		"/api/v1/chat/project-thread-cleanup": "POST", "/api/v1/chat/project-main-bind": "POST",
		"/api/v1/chat/projects": "GET", "/api/v1/chat/projects/create": "POST", "/api/v1/chat/projects/update": "POST", "/api/v1/chat/projects/purge": "POST",
		"/api/v1/chat/projects/memories": "GET", "/api/v1/chat/projects/memory/upsert": "POST", "/api/v1/chat/projects/memory/delete": "POST",
		"/api/v1/chat/projects/memory/history": "GET", "/api/v1/chat/projects/memory/restore": "POST",
		"/api/v1/task/pause": "POST", "/api/v1/task/cancel": "POST", "/api/v1/task/merge-request-publish": "POST",
		"/api/v1/task/list": "GET", "/api/v1/task/runtime-get": "GET", "/api/v1/task/create": "POST",
		"/api/v1/work/list": "GET", "/api/v1/task/queue-list": "GET", "/api/v1/task/followup-list": "POST", "/api/v1/work/overview": "GET", "/api/v1/work/merge-requests": "GET",
		"/api/v1/task/rebuild": "POST", "/api/v1/task/creation-retry": "POST", "/api/v1/task/learning-retry": "POST", "/api/v1/task/delete": "POST",
		"/api/v1/task/start-demo": "POST", "/api/v1/task/get-snapshot": "GET", "/api/v1/task/conversation-archive": "GET", "/api/v1/task/runtime-snapshots-list": "GET",
		"/api/v1/task/restore": "POST", "/api/v1/task/approval-decide": "POST", "/api/v1/task/get-event-content": "GET",
		"/api/v1/task/workspace":    "POST",
		"/api/v1/task/recovery-get": "GET", "/api/v1/task/diff-read": "GET", "/api/v1/worknode/restart": "POST", "/api/v1/worknode/resume": "POST",
		"/api/v1/worknode/files-list": "GET", "/api/v1/worknode/file-read": "GET",
		"/api/v1/chat/conversation-list": "GET", "/api/v1/chat/conversation-get": "GET", "/api/v1/chat/conversation-prepare": "POST", "/api/v1/chat/conversation-preparation": "GET", "/api/v1/chat/conversation-rename": "POST", "/api/v1/chat/conversation-delete": "POST", "/api/v1/chat/conversations/import": "POST", "/api/v1/chat/send": "POST", "/api/v1/chat/model-list-available": "GET",
		"/api/v1/chat/sidecar/send":     "POST",
		"/api/v1/chat/composer-predict": "POST",
		"/api/v1/chat/proposal-decide":  "POST", "/api/v1/chat/action-form-complete": "POST", "/api/v1/chat/turn-cancel": "POST",
		"/api/v1/chat/action-mode-get": "GET", "/api/v1/chat/action-mode-update": "POST",
		"/api/v1/chat/execution-preferences-update": "POST",
		"/api/v1/chat/session-files-list":           "GET", "/api/v1/chat/session-file-read": "GET",
		"/api/v1/chat/session/permission":        "POST",
		"/api/v1/chat/session-repositories-list": "GET", "/api/v1/chat/session-repository-changes": "GET", "/api/v1/chat/session-repository-diff": "GET",
		"/api/v1/chat/session-repository-clone":       "POST",
		"/api/v1/chat/session-repository-clone-start": "POST",
		"/api/v1/chat/session-repository-clone-list":  "GET",
		"/api/v1/chat/role-agent-state":               "GET", "/api/v1/chat/role-agent-recommend": "POST",
		"/api/v1/chat/question-list": "GET", "/api/v1/chat/question-respond": "POST",
		"/api/v1/chat/inbox-list":    "GET",
		"/api/v1/task/question-list": "GET", "/api/v1/task/question-respond": "POST",
		"/api/v1/chat/question-deliver":               "POST",
		"/api/v1/chat/role-agent-dispatch":            "POST",
		"/api/v1/chat/project-repository-clone-start": "POST",
		"/api/v1/chat/project-repository-clone-list":  "GET",
		"/api/v1/session/composer":                    "GET", "/api/v1/session/queue/control": "POST", "/api/v1/session/composer/send": "POST",
		"/api/v1/chat/queue/control": "POST", "/api/v1/chat/configuration": "POST",
		"/api/v1/chat/project-repositories":       "GET",
		"/api/v1/chat/project-workbench-snapshot": "GET", "/api/v1/chat/project-workbench-events": "GET", "/api/v1/chat/project-workbench-analytics": "GET",
		"/api/v1/chat/project-thread-dispatch": "POST", "/api/v1/chat/project-thread-dispatch-get": "GET",
		"/api/v1/chat/project-thread-dispatches": "GET", "/api/v1/chat/project-thread-dispatch-decision": "POST",
		"/api/v1/chat/project-thread-dispatch-cancel": "POST", "/api/v1/chat/project-thread-delivery": "GET",
		"/api/v1/chat/project-thread-delivery-capture": "POST", "/api/v1/chat/project-thread-archive": "POST",
		"/api/v1/chat/instructions-preview": "GET",
		"/api/v1/chat/role-agent-decide":    "POST", "/api/v1/chat/role-agent-leave": "POST",
		"/api/v1/chat/conversation-archive": "POST",
		"/api/v1/session/send":              "POST", "/api/v1/session/intervene": "POST",
		"/api/v1/observability/task-overview": "POST", "/api/v1/observability/task-trace": "POST",
		"/api/v1/observability/task-metrics": "POST", "/api/v1/observability/task-content": "POST",
		"/api/v1/observability/task-context": "POST",
		"/api/v1/observability/runs-list":    "GET", "/api/v1/observability/runs-resolve-task": "GET",
		"/api/v1/observability/runs-get": "GET", "/api/v1/observability/runs-purge": "POST",
		"/api/v1/observability/workspace-overview": "GET", "/api/v1/observability/workspace-heatmap": "GET",
		"/api/v1/observability/workspace-model-cost": "GET", "/api/v1/observability/sessions-list": "GET",
		"/api/v1/observability/sessions-get": "GET", "/api/v1/observability/status": "GET",
		"/api/v1/agent-ide/acquire": "POST", "/api/v1/agent-ide/acquire-control": "POST",
		"/api/v1/agent-ide/release-control": "POST", "/api/v1/agent-ide/intent": "POST",
	}
	routes := handler.routes()
	if len(routes) != 142 {
		t.Fatalf("route count = %d, want 142", len(routes))
	}
	for path, method := range want {
		got, ok := routes[path]
		if !ok || got.method != method {
			t.Errorf("route %s = %#v, want method %s", path, got, method)
		}
	}
}

func TestTaskListUsesOneBasedPaginationAndTopLevelTotal(t *testing.T) {
	tasks := &fakeTasks{list: []taskcontract.Snapshot{{TaskID: "a"}, {TaskID: "b"}, {TaskID: "c"}}}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	request := authenticatedRequest(http.MethodGet, "/api/v1/task/list?workspaceId=w&page=2&size=2", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Code  string                  `json:"code"`
		Data  []taskcontract.Snapshot `json:"data"`
		Total int                     `json:"total"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != "ok" || envelope.Total != 3 || len(envelope.Data) != 1 || envelope.Data[0].TaskID != "c" {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestStageFileListUsesPageSizeAndTopLevelTotal(t *testing.T) {
	tasks := &fakeTasks{stageFiles: []taskcontract.StageFile{{Path: "a"}, {Path: "b"}, {Path: "c"}}}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	request := authenticatedRequest(http.MethodGet, "/api/v1/worknode/files-list?workspaceId=w&taskId=t&workNodeId=s&scope=code&page=2&size=2", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Data  []taskcontract.StageFile `json:"data"`
		Total int                      `json:"total"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Total != 3 || len(envelope.Data) != 1 || envelope.Data[0].Path != "c" {
		t.Fatalf("envelope = %#v", envelope)
	}
}

func TestWorkNodeRestartAcceptsWorkNodeIDAndRejectsStageID(t *testing.T) {
	handler := New(Services{})
	for _, test := range []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{name: "canonical", body: `{"workspaceId":"w","taskId":"t","workNodeId":"review"}`, status: http.StatusServiceUnavailable, code: "worknode.restart_unavailable"},
		{name: "obsolete", body: `{"workspaceId":"w","taskId":"t","stageId":"review"}`, status: http.StatusBadRequest, code: "request.invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := authenticatedRequest(http.MethodPost, "/api/v1/worknode/restart", []byte(test.body))
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, test.status, recorder.Body.String())
			}
			var envelope struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.Code != test.code {
				t.Fatalf("code = %q, want %q", envelope.Code, test.code)
			}
		})
	}
}

func TestCommandStrictlyRejectsUnknownJSONFields(t *testing.T) {
	tasks := &fakeTasks{}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	request := authenticatedRequest(http.MethodPost, "/api/v1/task/delete", []byte(`{"workspaceId":"w","taskId":"t","clientKey":"leak"}`))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest || tasks.deleteCalls != 0 {
		t.Fatalf("status = %d, delete calls = %d, body = %s", recorder.Code, tasks.deleteCalls, recorder.Body.String())
	}
	assertCode(t, recorder, "request.invalid")
}

func TestCreateUsesTrustedPrincipalAndIdempotencyHeader(t *testing.T) {
	tasks := &fakeTasks{createdID: "task-1"}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	body := []byte(`{"workspaceId":"w","title":"Task","flowId":"flow","flowVersion":"v1","repository":"org/repo","baseBranch":"main","modelRef":{"gatewayId":"g","model":"m"},"larkConnectionId":"selected-lark","connectorSelections":[{"capabilityId":"public/issues","slot":"jira","connectorId":"work"}],"documents":[],"workItems":[]}`)
	request := authenticatedRequest(http.MethodPost, "/api/v1/task/create", body)
	request.Header.Set("Idempotency-Key", "create-1")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if len(tasks.created.ConnectorSelections) != 1 || tasks.created.ConnectorSelections[0] != (taskcontract.ConnectorSelection{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "work"}) {
		t.Fatal("explicit Connector selection lost")
	}
	if tasks.created.LarkConnectionID != "selected-lark" {
		t.Fatal("explicit CLI selection lost at HTTP boundary")
	}
	if tasks.created.CreatedByUserID != "user-1" || tasks.created.IdempotencyKey != "create-1" {
		t.Fatalf("created request = %#v", tasks.created)
	}
}

func TestCreateNormalizesTaskArtifactConfiguration(t *testing.T) {
	tests := []struct {
		name              string
		artifactConfig    string
		wantConfiguration bool
	}{
		{name: "omitted environment uses default", artifactConfig: `{"artifacts":[{"kind":"skill","id":"review","version":"1.0.0","templateVersion":"1"}]}`, wantConfiguration: true},
		{name: "empty default selection means no assets", artifactConfig: `{"environmentId":"default","artifacts":[]}`, wantConfiguration: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tasks := &fakeTasks{createdID: "task-1"}
			handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
			body := []byte(`{"workspaceId":"w","title":"Task","flowId":"flow","flowVersion":"v1","repository":"org/repo","baseBranch":"main","modelRef":{"gatewayId":"g","model":"m"},"documents":[],"workItems":[],"artifactConfiguration":` + test.artifactConfig + `}`)
			request := authenticatedRequest(http.MethodPost, "/api/v1/task/create", body)
			request.Header.Set("Idempotency-Key", "create-artifact-"+test.name)
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusAccepted {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			if (tasks.created.ArtifactConfiguration != nil) != test.wantConfiguration {
				t.Fatalf("artifact configuration = %#v", tasks.created.ArtifactConfiguration)
			}
			if tasks.created.ArtifactConfiguration != nil && tasks.created.ArtifactConfiguration.EnvironmentID != "default" {
				t.Fatalf("environment ID = %q", tasks.created.ArtifactConfiguration.EnvironmentID)
			}
		})
	}
}

func TestCreatePreservesSelectedTaskArtifactEnvironment(t *testing.T) {
	tasks := &fakeTasks{createdID: "task-1"}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	body := []byte(`{"workspaceId":"w","title":"Task","flowId":"flow","flowVersion":"v1","repository":"org/repo","baseBranch":"main","modelRef":{"gatewayId":"g","model":"m"},"documents":[],"workItems":[],"artifactConfiguration":{"environmentId":"workspace-env","artifacts":[{"kind":"mcp","id":"github","version":"1.0.0","templateVersion":"1.0.0"}]}}`)
	request := authenticatedRequest(http.MethodPost, "/api/v1/task/create", body)
	request.Header.Set("Idempotency-Key", "create-artifact-environment")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if tasks.created.ArtifactConfiguration == nil || tasks.created.ArtifactConfiguration.EnvironmentID != "workspace-env" {
		t.Fatalf("selected environment lost: %#v", tasks.created.ArtifactConfiguration)
	}
}

func TestCreateRejectsLegacyBodyIdempotencyField(t *testing.T) {
	tasks := &fakeTasks{}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
	request := authenticatedRequest(http.MethodPost, "/api/v1/task/create", []byte(`{"idempotencyKey":"body","workspaceId":"w","modelRef":{},"documents":[],"workItems":[]}`))
	request.Header.Set("Idempotency-Key", "body")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest || tasks.createCalls != 0 {
		t.Fatalf("status = %d, create calls = %d", recorder.Code, tasks.createCalls)
	}
}

func TestWorkspaceQueryRequiresTrustedPrincipal(t *testing.T) {
	handler := New(Services{Tasks: taskcontract.Application{Tasks: &fakeTasks{}}})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/task/list?workspaceId=w", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	assertCode(t, recorder, "auth.unauthenticated")
}

func TestKnownPathWrongMethodReturns405AndAllow(t *testing.T) {
	handler := New(Services{})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/task/create", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("status = %d, Allow = %q", recorder.Code, recorder.Header().Get("Allow"))
	}
}

func authenticatedRequest(method, target string, body []byte) *http.Request {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	principal := iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
	return request.WithContext(iam.WithPrincipal(request.Context(), principal))
}

func assertCode(t *testing.T, recorder *httptest.ResponseRecorder, want string) {
	t.Helper()
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != want {
		t.Fatalf("code = %q, want %q; body = %s", envelope.Code, want, recorder.Body.String())
	}
}

type fakeTasks struct {
	list        []taskcontract.Snapshot
	created     taskcontract.CreateRequest
	createdID   string
	createCalls int
	deleteCalls int
	stageFiles  []taskcontract.StageFile
}

func (f *fakeTasks) Create(_ context.Context, request taskcontract.CreateRequest) (string, error) {
	f.createCalls++
	f.created = request
	return f.createdID, nil
}
func (*fakeTasks) Rebuild(context.Context, string, string, string) (string, error) { return "", nil }
func (*fakeTasks) RetryCreation(context.Context, string, string) error             { return nil }
func (f *fakeTasks) Delete(context.Context, string, string) error {
	f.deleteCalls++
	return nil
}
func (f *fakeTasks) List(_ context.Context, query taskcontract.ListQuery) (taskcontract.ListPage, error) {
	return taskcontract.ListPage{Tasks: paginate(f.list, decode.Page{Page: query.Page, Size: query.Size}), Total: len(f.list)}, nil
}
func (*fakeTasks) Snapshot(context.Context, string, string) (taskcontract.Snapshot, error) {
	return taskcontract.Snapshot{}, nil
}
func (*fakeTasks) Intervene(context.Context, string, string, string, string) error { return nil }
func (*fakeTasks) QueueMessage(context.Context, string, string, string, string) error {
	return nil
}
func (*fakeTasks) ReadEventContent(context.Context, string, string, string, int64, int) (taskcontract.EventContentChunk, error) {
	return taskcontract.EventContentChunk{}, nil
}
func (f *fakeTasks) ListStageFiles(context.Context, string, string, string, taskcontract.StageFileScope) (taskcontract.StageFileList, error) {
	return taskcontract.StageFileList{Files: f.stageFiles}, nil
}
func (*fakeTasks) ReadStageFile(context.Context, string, string, string, taskcontract.StageFileScope, string, int64, int) (taskcontract.StageFileChunk, error) {
	return taskcontract.StageFileChunk{}, nil
}
func (*fakeTasks) ReadTaskDiff(context.Context, string, string, string, int64, int) (taskcontract.TaskDiffChunk, error) {
	return taskcontract.TaskDiffChunk{}, nil
}
