package developmentenvironment

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestExplicitStopIgnoresRuntimeActivityAndPreservesWorkspace(t *testing.T) {
	now := time.Now().UTC()
	repo := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	svc := newPersonalService(t, repo, provider, &now)
	p := identity.Principal{SubjectID: "user-a"}
	env, err := svc.Create(t.Context(), p, CreateRequest{Name: "manual-stop"})
	if err != nil {
		t.Fatal(err)
	}
	svc.runtimeActivity = runtimeActivityFunc(func(context.Context, Environment) (RuntimeActivity, error) {
		t.Fatal("manual stop must not require an idle observation")
		return RuntimeActivity{}, nil
	})
	got, err := svc.Stop(t.Context(), p, env.ID)
	if err != nil || got.DesiredState != DesiredStopped || got.WorkspaceReference != env.WorkspaceReference || provider.stopCount != 1 || provider.deleteWorkspaceCount != 0 {
		t.Fatalf("explicit stop=%+v err=%v", got, err)
	}
	// Provider may still report a ready old Pod while suspension converges.
	provider.status.Ready, provider.status.Phase = true, sandbox.PhaseRunning
	if _, err = svc.TerminalProxy(t.Context(), p, env.ID); !errors.Is(err, ErrLifecycle) {
		t.Fatalf("stopping runtime accepted a new terminal: %v", err)
	}
	if _, _, err = svc.ConversationWorkspaceEndpoint(t.Context(), p); !errors.Is(err, ErrLifecycle) {
		t.Fatalf("stopping runtime accepted a new conversation request: %v", err)
	}
}

func TestUnknownRuntimeActivityDoesNotAutoStop(t *testing.T) {
	now := time.Now().UTC()
	repo := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	svc := newPersonalService(t, repo, provider, &now)
	p := identity.Principal{SubjectID: "user-a"}
	if _, err := svc.Create(t.Context(), p, CreateRequest{Name: "old-runner", IdleTimeoutMinutes: intPointer(15)}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	for _, activity := range []runtimeActivityFunc{
		func(context.Context, Environment) (RuntimeActivity, error) {
			return RuntimeActivity{}, errors.New("old runtime returned 404")
		},
		func(context.Context, Environment) (RuntimeActivity, error) { return RuntimeActivity{}, nil },
		func(context.Context, Environment) (RuntimeActivity, error) {
			return RuntimeActivity{LastActivityAt: now.Add(time.Hour)}, nil
		},
	} {
		svc.runtimeActivity = activity
		if err := svc.ReconcileIdle(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if provider.stopCount != 0 {
		t.Fatal("unknown activity was treated as idle")
	}
}

func TestRuntimeActivityHTTPRequiresIdentityAndCompleteObservation(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		valid      bool
	}{
		{"idle", `{"active":false,"lastActivityAt":"2026-09-12T00:00:00Z"}`, 200, true},
		{"active", `{"active":true,"lastActivityAt":"2026-09-12T00:00:00Z"}`, 200, true},
		{"missing-active", `{"lastActivityAt":"2026-09-12T00:00:00Z"}`, 200, false},
		{"missing-time", `{"active":false}`, 200, false},
		{"old-runner", `{}`, 404, false},
		{"broken", `{}`, 503, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/internal/v1/runtime-activity" || r.Header.Get("X-Forwarded-User") != "user-a" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
					t.Error("runtime scope missing")
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			host, port, _ := net.SplitHostPort(server.Listener.Addr().String())
			number, _ := strconv.Atoi(port)
			observer := newHTTPRuntimeActivityObserver()
			_, err := observer.Observe(t.Context(), Environment{OwnerID: "user-a", Generation: 7, PodIP: host, ManagedServices: []ManagedService{{ID: "workspace-api", Port: int32(number)}}})
			if (err == nil) != test.valid {
				t.Fatalf("valid=%v err=%v", test.valid, err)
			}
		})
	}
}

func TestRuntimeActivityHTTPDecodesActiveReasonsAndProcessCount(t *testing.T) {
	for _, tc := range []struct {
		name        string
		body        string
		wantReasons []string
		wantCount   int
	}{
		{
			name:        "with reasons and process count",
			body:        `{"active":true,"lastActivityAt":"2026-09-12T00:00:00Z","activeReasons":["user_process","terminal_io"],"userProcessCount":3}`,
			wantReasons: []string{"user_process", "terminal_io"},
			wantCount:   3,
		},
		{
			name:        "legacy response without diagnostics",
			body:        `{"active":false,"lastActivityAt":"2026-09-12T00:00:00Z"}`,
			wantReasons: nil,
			wantCount:   0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			host, port, _ := net.SplitHostPort(server.Listener.Addr().String())
			number, _ := strconv.Atoi(port)
			observer := newHTTPRuntimeActivityObserver()
			got, err := observer.Observe(t.Context(), Environment{OwnerID: "user-a", Generation: 7, PodIP: host, ManagedServices: []ManagedService{{ID: "workspace-api", Port: int32(number)}}})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.ActiveReasons, tc.wantReasons) || got.UserProcessCount != tc.wantCount {
				t.Fatalf("got = %#v, want reasons=%#v count=%d", got, tc.wantReasons, tc.wantCount)
			}
		})
	}
}
