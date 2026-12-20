package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestBrowserFeatureTargetsOwnedRuntimeAndPreservesPVC(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 3}}
	service := newPersonalService(t, repository, provider, &now)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "existing"})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var status atomic.Int32
	status.Store(200)
	var commandMode atomic.Value
	commandMode.Store("")
	var missingMode atomic.Bool
	var legacyCacheMetadata atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-Forwarded-User") != owner.SubjectID || r.Header.Get("X-Fusion-Runtime-Generation") != "3" || r.URL.Path != "/internal/v1/runtime-features/browser" {
			t.Error("runtime identity fence missing")
		}
		if r.Method == http.MethodPost {
			var input runtimefeature.Command
			if json.NewDecoder(r.Body).Decode(&input) != nil || input.Action != "enable" || input.OperationID != "op-one" {
				t.Error("invalid runtime command")
			}
			commandMode.Store(input.Mode)
		}
		w.WriteHeader(int(status.Load()))
		if missingMode.Load() {
			_ = json.NewEncoder(w).Encode(runtimefeature.Status{ID: "browser", State: "not_installed", Revision: 1, Version: "test"})
			return
		}
		cachePresent := true
		result := runtimefeature.Status{ID: "browser", State: "not_installed", Revision: 1, Version: "test", Mode: runtimefeature.ModeHeaded, DownloadCachePresent: &cachePresent}
		if legacyCacheMetadata.Load() {
			result.DownloadCachePresent = nil
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	service.artifactInstallationClient = &http.Client{Transport: artifactRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "10.0.0.8:8081" {
			t.Error("caller controlled target")
		}
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
	queried, err := service.BrowserFeature(t.Context(), owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 状态里的 mode 由 Sandbox 透传，控制面不重复建模。
	if queried.Mode != runtimefeature.ModeHeaded || queried.DownloadCachePresent == nil || !*queried.DownloadCachePresent {
		t.Fatalf("runtime status metadata lost: %+v", queried)
	}
	input := BrowserFeatureCommand{ID: created.ID, Command: runtimefeature.Command{Action: "enable", OperationID: "op-one", ExpectedRevision: 1, Mode: runtimefeature.ModeHeaded}}
	if _, err := service.ControlBrowserFeature(t.Context(), owner, input); err != nil {
		t.Fatal(err)
	}
	if commandMode.Load() != runtimefeature.ModeHeaded {
		t.Fatalf("command mode lost: %v", commandMode.Load())
	}
	if _, err := service.BrowserFeature(t.Context(), identity.Principal{SubjectID: "other"}, created.ID); err == nil {
		t.Fatal("foreign owner reached runtime")
	}
	if calls.Load() != 2 {
		t.Fatal("foreign request caused network access")
	}
	legacyCacheMetadata.Store(true)
	queried, err = service.BrowserFeature(t.Context(), owner, created.ID)
	if err != nil || queried.DownloadCachePresent != nil {
		t.Fatalf("legacy runtime cache metadata was invented: %+v %v", queried, err)
	}
	// 旧 Runtime 状态只有接口没有 mode：必须提示更新，不能返回空 mode 让页面崩溃。
	missingMode.Store(true)
	if _, err := service.BrowserFeature(t.Context(), owner, created.ID); !errors.Is(err, ErrRuntimeFeatureUnsupported) {
		t.Fatalf("missing mode accepted: %v", err)
	}
	for _, test := range []struct {
		status int32
		want   error
	}{{400, ErrInvalid}, {403, ErrForbidden}, {404, ErrRuntimeFeatureUnsupported}, {409, ErrRuntimeFeatureConflict}, {503, ErrRuntimeFeatureUnavailable}} {
		status.Store(test.status)
		if _, err := service.BrowserFeature(t.Context(), owner, created.ID); !errors.Is(err, test.want) {
			t.Fatalf("status=%d err=%v", test.status, err)
		}
	}
	stored, err := repository.GetPersonalEnvironment(context.Background(), owner.SubjectID)
	if err != nil || stored.WorkspaceReference != created.WorkspaceReference {
		t.Fatal("feature command altered PVC")
	}
}

func TestBrowserFeatureRejectsInvalidCommandBeforeTransport(t *testing.T) {
	service := &Service{}
	for _, command := range []runtimefeature.Command{
		{Action: "unknown", OperationID: "one", ExpectedRevision: 1},
		{Action: "enable", OperationID: "", ExpectedRevision: 1},
		{Action: "enable", OperationID: "one", ExpectedRevision: 0},
		{Action: "enable", OperationID: "one", ExpectedRevision: 1, Mode: "visible"},
		{Action: "start", OperationID: "one", ExpectedRevision: 1, Mode: "HEADED"},
	} {
		if _, err := service.ControlBrowserFeature(t.Context(), identity.Principal{}, BrowserFeatureCommand{ID: "one", Command: command}); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid command reached transport")
		}
	}
	if _, err := service.BrowserFeature(t.Context(), identity.Principal{}, ""); !errors.Is(err, ErrInvalid) {
		t.Fatal("empty identity reached transport")
	}
}
