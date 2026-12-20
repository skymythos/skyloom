package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	ideaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/ide"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
)

type ideTasks struct{ fakeTasks }

func (*ideTasks) Snapshot(context.Context, string, string) (taskcontract.Snapshot, error) {
	return taskcontract.Snapshot{RuntimeAvailable: true, RuntimeGeneration: 3, WorkNodes: []taskcontract.StageSnapshot{{ID: "code", Attempt: 2, Status: taskcontract.StageRunning}}}, nil
}

type ideRuntime struct {
	sandboxaccess.RuntimeService
	generation int
}

func (runtime ideRuntime) GetRuntimeInstance(context.Context, string, string) (remotetask.AgentRuntimeInstance, error) {
	return remotetask.AgentRuntimeInstance{Ready: true, RuntimeGeneration: runtime.generation}, nil
}

func ideFixture(t *testing.T, generation int) (*Handler, *sandboxaccesssemantic.Sealer) {
	t.Helper()
	sealer, err := sandboxaccesssemantic.NewSealer([]byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := sandboxaccess.New(sandboxaccess.Config{Sealer: sealer, Runtime: ideRuntime{generation: generation}, SandboxGatewayURL: "https://sandbox.example", ResolverToken: "resolver-secret"})
	if err != nil {
		t.Fatal(err)
	}
	return New(Services{Tasks: taskcontract.Application{Tasks: &ideTasks{}}, IDE: ideaccess.New(0), IDELauncher: launcher}), sealer
}

const ideRequestBody = `{"workspaceId":"w","taskId":"task-1","runtimeGeneration":3,"workNodeId":"code","attempt":2}`

func TestIDEAcquireReturnsGatewayBootstrap(t *testing.T) {
	handler, sealer := ideFixture(t, 3)
	var cookies []*http.Cookie
	var previousGrantID string
	for _, operation := range []struct {
		path, mode string
		status     int
	}{
		{"acquire", "observe", http.StatusCreated},
		{"acquire-control", "control", http.StatusOK},
		{"release-control", "observe", http.StatusOK},
	} {
		request := authenticatedRequest(http.MethodPost, "/api/v1/agent-ide/"+operation.path, []byte(ideRequestBody))
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != operation.status {
			t.Fatalf("%s status = %d: %s", operation.path, response.Code, response.Body.String())
		}
		var envelope struct {
			Data struct {
				LaunchPath string `json:"launchPath"`
				Mode       string `json:"mode"`
			} `json:"data"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		launch, err := url.Parse(envelope.Data.LaunchPath)
		if err != nil || launch.Scheme != "https" || launch.Host != "sandbox.example" || launch.Path != "/_auth" {
			t.Fatalf("IDE launch must exchange a Sandbox Gateway session, got %q", envelope.Data.LaunchPath)
		}
		fragment, err := url.ParseQuery(launch.Fragment)
		if err != nil {
			t.Fatal(err)
		}
		grant, err := sealer.Open(fragment.Get("token"))
		if err != nil {
			t.Fatal(err)
		}
		if grant.GetSubjectId() != "user-1" || grant.GetWorkspaceId() != "w" || grant.GetTaskId() != "task-1" || grant.GetRuntimeGeneration() != 3 || grant.GetTarget() != "g/3/worknodes/code/attempts/2/" || fragment.Get("target") != grant.GetTarget() || fragment.Get("app") != "agent" {
			t.Fatal("IDE grant does not match the authenticated Attempt scope")
		}
		path := "/sandboxes/w/task-1/agent/g/3/worknodes/code/attempts/2/"
		if app, ok := sandboxaccesssemantic.AppFromPath(grant, path); !ok || app != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT {
			t.Fatal("Gateway cannot route the issued IDE grant")
		}
		for _, forbidden := range []string{strings.Replace(path, "/attempts/2/", "/attempts/3/", 1), strings.Replace(path, "/g/3/", "/g/4/", 1), "/runtime-ide/w/w/tasks/task-1/g/3/worknodes/code/attempts/2/"} {
			if _, ok := sandboxaccesssemantic.AppFromPath(grant, forbidden); ok {
				t.Fatalf("grant allows another scope: %s", forbidden)
			}
		}
		if envelope.Data.Mode != operation.mode || grant.GetGrantId() == previousGrantID {
			t.Fatalf("%s did not issue a fresh %s launch", operation.path, operation.mode)
		}
		previousGrantID = grant.GetGrantId()
		cookies = response.Result().Cookies()
	}
}

func TestIDEAcquireFailsClosed(t *testing.T) {
	for _, test := range []struct {
		name, body, code   string
		generation, status int
		disabled, viewer   bool
	}{
		{name: "generation changed during launch", body: ideRequestBody, generation: 4, status: http.StatusConflict, code: "agent_ide.runtime_unavailable"},
		{name: "gateway disabled", body: ideRequestBody, generation: 3, disabled: true, status: http.StatusServiceUnavailable, code: "agent_ide.unavailable"},
		{name: "unknown attempt", body: strings.Replace(ideRequestBody, `"attempt":2`, `"attempt":3`, 1), generation: 3, status: http.StatusNotFound, code: "agent_ide.attempt_not_found"},
		{name: "viewer", body: ideRequestBody, generation: 3, viewer: true, status: http.StatusForbidden, code: "agent_ide.forbidden"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler, _ := ideFixture(t, test.generation)
			if test.disabled {
				handler.services.IDELauncher = nil
			}
			request := authenticatedRequest(http.MethodPost, "/api/v1/agent-ide/acquire", []byte(test.body))
			if test.viewer {
				request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}))
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d: %s", response.Code, response.Body.String())
			}
			assertCode(t, response, test.code)
			if len(response.Result().Cookies()) != 0 || strings.Contains(response.Body.String(), "launchPath") {
				t.Fatal("failed IDE request returned access credentials")
			}
		})
	}
}

func TestIDEIntentDoesNotRequireGatewayLauncher(t *testing.T) {
	handler, _ := ideFixture(t, 3)
	handler.services.IDELauncher = nil
	scope := ideaccess.Scope{WorkspaceID: "w", TaskID: "task-1", RuntimeGeneration: 3, WorkNodeID: "code", Attempt: 2}
	lease, err := handler.services.IDE.Acquire(scope, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = handler.services.IDE.AcquireControl(lease.ID, "user-1", false); err != nil {
		t.Fatal(err)
	}
	body := strings.TrimSuffix(ideRequestBody, "}") + `,"intent":"followup","message":"Continue"}`
	request := authenticatedRequest(http.MethodPost, "/api/v1/agent-ide/intent", []byte(body))
	request.AddCookie(&http.Cookie{Name: ideaccess.CookieName(scope), Value: lease.ID})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("intent status = %d: %s", response.Code, response.Body.String())
	}
}
