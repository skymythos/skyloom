package runtimeadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestCreateEnvironmentIdlePolicyRoundTrip(t *testing.T) {
	for _, test := range []struct {
		name   string
		policy string
		want   string
		status int
	}{
		{name: "never", policy: `,"idleTimeoutMinutes":null`, want: "null", status: http.StatusCreated},
		{name: "explicit minutes", policy: `,"idleTimeoutMinutes":45`, want: "45", status: http.StatusCreated},
		{name: "omitted defaults", want: "60", status: http.StatusCreated},
		{name: "legacy never", policy: `,"neverStop":true`, want: "null", status: http.StatusCreated},
		{name: "invalid string", policy: `,"idleTimeoutMinutes":"never"`, status: http.StatusBadRequest},
		{name: "invalid zero", policy: `,"idleTimeoutMinutes":0`, status: http.StatusBadRequest},
		{name: "invalid maximum", policy: `,"idleTimeoutMinutes":1441`, status: http.StatusBadRequest},
		{name: "conflicting legacy policy", policy: `,"idleTimeoutMinutes":45,"neverStop":true`, status: http.StatusBadRequest},
		{name: "unknown field", policy: `,"idleTimeoutMinutes":null,"unexpected":true`, status: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &idlePolicyRepository{}
			service, err := developmentenvironment.New(developmentenvironment.Config{
				Provider: &idlePolicyProvider{}, EnvironmentRepository: repository,
				InstallationID: "fusion-test", Image: "registry.example/development@sha256:" + strings.Repeat("a", 64),
			})
			if err != nil {
				t.Fatal(err)
			}
			handler := New(Services{DevelopmentEnvironments: service})
			payload := `{"name":"personal-dev","size":"standard","imageTemplateId":"default"` + test.policy + `}`
			created := httptest.NewRecorder()
			handler.ServeHTTP(created, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/create", []byte(payload)))
			if created.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", created.Code, test.status, created.Body.String())
			}
			if test.status != http.StatusCreated {
				if repository.record.ID != "" {
					t.Fatal("invalid policy created an environment")
				}
				return
			}
			assertIdlePolicyResponse(t, created, test.want)
			read := httptest.NewRecorder()
			handler.ServeHTTP(read, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/get", nil))
			if read.Code != http.StatusOK {
				t.Fatalf("get status = %d", read.Code)
			}
			assertIdlePolicyResponse(t, read, test.want)
			if test.want == "null" && repository.record.IdleTimeoutSeconds != nil {
				t.Fatal("never policy was not persisted as null")
			}
		})
	}
}

func assertIdlePolicyResponse(t *testing.T, response *httptest.ResponseRecorder, want string) {
	t.Helper()
	var envelope struct {
		Data struct {
			IdleTimeoutMinutes json.RawMessage `json:"idleTimeoutMinutes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if got := string(envelope.Data.IdleTimeoutMinutes); got != want {
		t.Fatalf("idleTimeoutMinutes = %s, want %s", got, want)
	}
}

// 仅替换基础设施；请求解码、策略规范化、聚合写入和响应投影使用真实代码。
type idlePolicyRepository struct {
	developmentenvironment.PersonalEnvironmentRepository
	lifecycleMu      sync.Mutex
	lifecycleVersion uint64
	record           developmentenvironment.PersonalEnvironment
}

func (r *idlePolicyRepository) WithLifecycleLock(ctx context.Context, _ string, action func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !r.lifecycleMu.TryLock() {
		return developmentenvironment.ErrBusy
	}
	defer r.lifecycleMu.Unlock()
	return action()
}

func (r *idlePolicyRepository) GetPersonalEnvironment(_ context.Context, userID string) (developmentenvironment.PersonalEnvironment, error) {
	if r.record.ID == "" || r.record.UserID != userID {
		return developmentenvironment.PersonalEnvironment{}, developmentenvironment.ErrPersonalEnvironmentNotFound
	}
	return r.record, nil
}

func (r *idlePolicyRepository) CreatePersonalEnvironment(_ context.Context, record developmentenvironment.PersonalEnvironment) (developmentenvironment.PersonalEnvironment, error) {
	record.Revision = 1
	r.record = record
	return record, nil
}

func (r *idlePolicyRepository) SavePersonalEnvironment(_ context.Context, record developmentenvironment.PersonalEnvironment, expected uint64) (developmentenvironment.PersonalEnvironment, error) {
	if r.record.ID != record.ID || r.record.Revision != expected {
		return developmentenvironment.PersonalEnvironment{}, developmentenvironment.ErrPersonalEnvironmentRevisionConflict
	}
	record.Revision = expected + 1
	r.record = record
	return record, nil
}

type idlePolicyProvider struct {
	sandbox.Provider
	sandbox.PersistentWorkspaceProvider
}

func (*idlePolicyProvider) EnsurePersistentWorkspace(_ context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	return sandbox.PersistentWorkspaceStatus{Reference: "dev-pvc-" + workspace.BootstrapEnvironmentID, Identity: "test-pvc-uid", SizeGiB: 50, StorageProfile: "test"}, nil
}

func (*idlePolicyProvider) Create(_ context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	return sandbox.Handle{ID: "test:" + spec.SandboxID, TaskID: spec.TaskID, InstallationID: spec.InstallationID}, nil
}

func (*idlePolicyProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	return sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}, nil
}

func (r *idlePolicyRepository) WithLifecycleOperation(ctx context.Context, userID string, action func(context.Context) error) error {
	return r.WithLifecycleLock(ctx, userID, func() error {
		r.lifecycleVersion++
		var active atomic.Bool
		active.Store(true)
		defer active.Store(false)
		operation := sandbox.WithLifecycleOperation(ctx, r.lifecycleVersion, func(context.Context) error {
			if !active.Load() {
				return sandbox.ErrLifecycleSuperseded
			}
			return nil
		})
		return action(operation)
	})
}

func (*idlePolicyProvider) FenceLifecycleOperation(ctx context.Context, _ sandbox.Handle, _, _ string) error {
	return sandbox.CheckLifecycleOperation(ctx)
}
