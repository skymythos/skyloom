package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func managedWire(input managedruntime.StartRequest) managedrole.StartRequest {
	return managedrole.StartRequest{AgentID: input.Definition.AgentID, InvocationID: input.InvocationID, WorkspaceID: input.Workspace.WorkspaceID, ConversationID: input.Workspace.ConversationID, SessionID: input.SessionID, TurnID: input.TurnID, ReleaseID: input.Definition.ReleaseID, ReleaseDigest: input.Definition.ReleaseDigest, RolePrompt: input.Definition.RolePrompt, Instruction: input.Instruction, Model: managedrole.Model{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, ProviderID: "provider", ModelID: "model", Protocol: "openai-responses", BaseURL: "https://model.example/v1", APIKey: "private-test-key"}}
}

func TestManagedExecutionClientBindsIdentityAndNeverMigratesOriginalRuntime(t *testing.T) {
	t.Parallel()
	generation, requests, preparations := uint64(3), 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("X-Forwarded-User") != "user" {
			t.Error("user binding missing")
		}
		if r.Method == http.MethodPost {
			var wire managedrole.StartRequest
			if json.NewDecoder(r.Body).Decode(&wire) != nil || wire.AgentID != "stable-agent" || wire.WorkspaceID != "workspace" || wire.ConversationID != "conversation" || wire.Model.APIKey != "private-test-key" || r.Header.Get("X-Fusion-Runtime-Generation") != "3" {
				t.Error("start binding invalid")
			}
		} else if r.URL.Query().Get("executionId") != "exec" || r.URL.Query().Get("conversationId") != "conversation" || r.Header.Get("X-Fusion-Runtime-Generation") != "3" {
			t.Error("poll must use original runtime")
		}
		_ = json.NewEncoder(w).Encode(managedrole.Execution{ExecutionID: "exec", State: managedrole.StateWorking})
	}))
	defer server.Close()
	client := managedRoleExecutionClient{endpoint: testManagedEndpoint(server.URL, func() uint64 { return generation }), prepare: func(_ context.Context, _ identity.Principal, input managedruntime.StartRequest) (managedrole.StartRequest, error) {
		preparations++
		return managedWire(input), nil
	}}
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	target := &collaboration.ExecutionTarget{OwnerID: "user", EnvironmentID: "env", Generation: 3}
	input := managedruntime.StartRequest{Target: target, InvocationID: "invocation", SessionID: "session", TurnID: "turn", UserID: "user", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation", Path: "/workspace/sessions/workspace/conversation", EnvironmentGeneration: 3}, Definition: managedruntime.Definition{AgentID: "stable-agent", ReleaseID: "release", ReleaseDigest: "sha256:digest", RolePrompt: "Review"}, Instruction: "Review files"}
	result, err := client.Start(t.Context(), principal, input)
	if err != nil || result.ID != "exec" || result.State != managedruntime.StateWorking {
		t.Fatalf("start = %#v, %v", result, err)
	}
	generation = 4
	if _, err = client.Start(t.Context(), principal, input); !errors.Is(err, managedruntime.ErrUnavailable) {
		t.Fatalf("stale generation = %v", err)
	}
	if preparations != 1 {
		t.Fatalf("stale generation prepared secrets %d times", preparations)
	}
	if _, err = client.Get(t.Context(), principal, "workspace", "conversation", "exec", target); !errors.Is(err, managedruntime.ErrUnavailable) {
		t.Fatalf("old target must remain unavailable: %v", err)
	}
	generation = 3
	if _, err = client.Get(t.Context(), principal, "workspace", "conversation", "exec", target); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("requests %d", requests)
	}
	if _, err = client.Get(t.Context(), principal, "other", "conversation", "exec", target); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestManagedExecutionClientNeverFollowsRedirectsOrExposesBodies(t *testing.T) {
	t.Parallel()
	redirectCalls := 0
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirectCalls++ }))
	defer destination.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", destination.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = w.Write([]byte("private-test-key"))
	}))
	defer server.Close()
	client := managedRoleExecutionClient{endpoint: testManagedEndpoint(server.URL, func() uint64 { return 1 })}
	target := &collaboration.ExecutionTarget{OwnerID: "user", EnvironmentID: "env", Generation: 1}
	_, err := client.Get(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, "workspace", "conversation", "exec", target)
	if err == nil || strings.Contains(err.Error(), "private-test-key") || redirectCalls != 0 {
		t.Fatalf("redirect=%d err=%v", redirectCalls, err)
	}
}

func TestIndependentMemberClientUsesModelBridgeAndClosesItOnTerminal(t *testing.T) {
	t.Parallel()
	var closed atomic.Int32
	var gitResolved atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == managedrole.CancelPath {
			w.WriteHeader(202)
			return
		}
		if r.Method == http.MethodPost {
			var wire managedrole.StartRequest
			if json.NewDecoder(r.Body).Decode(&wire) != nil || wire.RuntimeID != "codex" || wire.Model.BaseURL != "http://control-plane/model" || wire.Model.APIKey != "scoped-token" || wire.ActionMode != "automatic" {
				t.Error("native member did not use frozen binding and scoped model")
			}
			if len(wire.GitCredentials) != 1 || wire.GitCredentials[0].Token != "current-user-git" || wire.GitCredentials[0].Identity != "github:1:2" {
				t.Error("native member did not receive current owner Git credentials")
			}
			_ = json.NewEncoder(w).Encode(managedrole.Execution{ExecutionID: "exec-native", State: managedrole.StateWorking})
			return
		}
		_ = json.NewEncoder(w).Encode(managedrole.Execution{ExecutionID: "exec-native", State: managedrole.StateCompleted, Text: "done"})
	}))
	defer server.Close()
	grants := newMemberModelGrants(memberModelBridgeFunc(func(_ context.Context, _, _, _ string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
		model.BaseURL = "http://control-plane/model"
		model.APIKey = "scoped-token"
		return model, func() { closed.Add(1) }, nil
	}))
	client := managedRoleExecutionClient{memberModels: grants, gitCredentials: func(_ context.Context, p identity.Principal) ([]agentbotv1.GitCredential, error) {
		if p.SubjectID != "user" {
			t.Error("Git credential owner changed")
		}
		gitResolved.Add(1)
		return []agentbotv1.GitCredential{{ScopeURL: "https://github.com", Username: "x-access-token", Token: "current-user-git", Identity: "github:1:2"}}, nil
	}, endpoint: testManagedEndpoint(server.URL, func() uint64 { return 3 }), prepare: func(_ context.Context, _ identity.Principal, input managedruntime.StartRequest) (managedrole.StartRequest, error) {
		wire := managedWire(input)
		wire.RuntimeID = "codex"
		wire.ActionMode = "automatic"
		wire.GitCredentials = []agentbotv1.GitCredential{{Token: "untrusted-preparer-secret"}}
		return wire, nil
	}}
	target := &collaboration.ExecutionTarget{OwnerID: "user", EnvironmentID: "env", Generation: 3}
	input := managedruntime.StartRequest{Target: target, UserID: "user", InvocationID: "invoke", SessionID: "member", TurnID: "turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation", EnvironmentGeneration: 3}, Definition: managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review"}, Instruction: "Check", ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}}
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	result, err := client.Start(t.Context(), principal, input)
	if err != nil || result.State != managedruntime.StateWorking || closed.Load() != 0 || gitResolved.Load() != 1 {
		t.Fatalf("start state=%s closed=%d err=%v", result.State, closed.Load(), err)
	}
	result, err = client.Get(t.Context(), principal, "workspace", "conversation", result.ID, target)
	if err != nil || result.State != managedruntime.StateCompleted || closed.Load() != 1 {
		t.Fatalf("terminal state=%s closed=%d err=%v", result.State, closed.Load(), err)
	}
	if err = client.Cancel(t.Context(), principal, "workspace", "conversation", "exec-native", target); err != nil {
		t.Fatalf("cancel managed execution: %v", err)
	}
}

func testManagedEndpoint(baseURL string, currentGeneration func() uint64) func(context.Context, identity.Principal, string, uint64) (string, uint64, error) {
	return func(_ context.Context, principal identity.Principal, id string, generation uint64) (string, uint64, error) {
		if principal.SubjectID != "user" || id != "env" || currentGeneration() != generation {
			return "", 0, managedruntime.ErrUnavailable
		}
		return baseURL, generation, nil
	}
}

func TestManagedExecutionRejectsMissingAndForeignTargetsBeforeHTTP(t *testing.T) {
	t.Parallel()
	calls := 0
	client := managedRoleExecutionClient{endpoint: func(context.Context, identity.Principal, string, uint64) (string, uint64, error) {
		calls++
		return "http://127.0.0.1:1", 1, nil
	}}
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	for _, target := range []*collaboration.ExecutionTarget{nil, {}, {OwnerID: "foreign", EnvironmentID: "env", Generation: 1}, {OwnerID: "user", EnvironmentID: "env"}} {
		if _, err := client.Get(t.Context(), p, "workspace", "conversation", "exec", target); !errors.Is(err, managedruntime.ErrUnavailable) {
			t.Fatalf("target %#v: %v", target, err)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid target reached endpoint resolver %d times", calls)
	}
}

func TestManagedReconcileRevokedOwnerReturnsStateOnlyFromOriginalTarget(t *testing.T) {
	t.Parallel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path == managedrole.CancelPath {
			w.WriteHeader(202)
			return
		}
		_ = json.NewEncoder(w).Encode(managedrole.Execution{ExecutionID: "exec", State: managedrole.StateWorking})
	}))
	defer server.Close()
	client := managedRoleExecutionClient{endpoint: testManagedEndpoint(server.URL, func() uint64 { return 3 })}
	target := &collaboration.ExecutionTarget{OwnerID: "user", EnvironmentID: "env", Generation: 3}
	state, err := client.Reconcile(t.Context(), identity.Principal{SubjectID: "user"}, "workspace", "conversation", "exec", target)
	if err != nil || state != managedruntime.StateWorking || calls != 2 {
		t.Fatalf("reconcile: state=%s calls=%d err=%v", state, calls, err)
	}
	target.EnvironmentID = "old-env"
	if _, err = client.Reconcile(t.Context(), identity.Principal{SubjectID: "user"}, "workspace", "conversation", "exec", target); !errors.Is(err, managedruntime.ErrUnavailable) || calls != 2 {
		t.Fatalf("old machine must remain unknown: calls=%d err=%v", calls, err)
	}
}
