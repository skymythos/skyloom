package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func newRunAdmissionManager(t *testing.T, maxLive int, localCLI func(context.Context, api.RunRequest) ([]string, error)) *Manager {
	t.Helper()
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, MaxLiveSessions: maxLive,
		Commands: map[string][]string{"codex": {"python3", script}}, LocalCLIEnvironment: localCLI})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	return manager
}

func runAdmissionRequest(conversation, turnID, prompt string) api.RunRequest {
	return api.RunRequest{WorkspaceID: "ws-1", ConversationID: conversation, TurnID: turnID,
		RuntimeID: "codex", RuntimeGeneration: 7, Model: api.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"},
		Prompt: prompt, ActionMode: "automatic"}
}

func TestLarkCLILeaseRetiresNativeProcessAfterTurn(t *testing.T) {
	manager := newRunAdmissionManager(t, 1, nil)
	first := runAdmissionRequest("cli-lease", "first", "one")
	first.LarkCLI = []api.LarkCLIConnection{{ID: "connection", Provider: "lark", AppID: "app", ExternalSubject: "user", ExternalTenantID: "tenant", URL: "https://control.example/cli", Token: "secret-lease-token", GrantedScopes: []string{"im:message"}}}
	if err := manager.Run(t.Context(), "user-1", 7, first, func(api.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	_, live := manager.live[key(first.WorkspaceID, first.ConversationID)]
	manager.mu.Unlock()
	if live {
		t.Fatal("native process retained CLI lease after the turn")
	}
	second := runAdmissionRequest("cli-lease", "second", "two")
	if err := manager.Run(t.Context(), "user-1", 7, second, func(api.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	rt := manager.live[key(second.WorkspaceID, second.ConversationID)]
	manager.mu.Unlock()
	if rt == nil || rt.connectionFingerprint != manager.native.Fingerprint(second.RuntimeID, second.Model, second.MCPServers, second.GitCredentials, second.LarkCLI) {
		t.Fatal("subsequent turn did not start a clean native process")
	}
}

func TestNativeAdmissionRejectionReleasesReservedCapacityBeforeProcessStart(t *testing.T) {
	manager := newRunAdmissionManager(t, 1, nil)
	input := runAdmissionRequest("admission-reject", "first", "one")
	publish := func(api.Event) error { return nil }
	if err := manager.RunWithAdmission(t.Context(), "user-1", 7, input, nil, publish); err == nil {
		t.Fatal("nil admission accepted")
	}
	if len(manager.state.Turns) != 0 {
		t.Fatal("nil admission mutated turn ledger")
	}
	rejected := errors.New("admission rejected")
	called := 0
	err := manager.RunWithAdmission(t.Context(), "user-1", 7, input, func() (api.RunRequest, error) {
		called++
		return api.RunRequest{}, rejected
	}, publish)
	if !errors.Is(err, rejected) || called != 1 {
		t.Fatalf("admission result=%v calls=%d", err, called)
	}
	manager.mu.Lock()
	starting, live := manager.starting, len(manager.live)
	status := manager.state.Turns[turnKey(input.WorkspaceID, input.ConversationID, input.TurnID, "")].Status
	manager.mu.Unlock()
	if starting != 0 || live != 0 || status != "failed" {
		t.Fatalf("rejected admission stranded capacity: starting=%d live=%d status=%s", starting, live, status)
	}
	if _, err := os.Stat(filepath.Join(manager.cfg.Root, "sessions", "ws-1", input.ConversationID, "new-sessions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("native process started before admission: %v", err)
	}
	next := input
	next.TurnID, next.Prompt = "second", "two"
	if err := manager.RunWithAdmission(t.Context(), "user-1", 7, next, func() (api.RunRequest, error) { return next, nil }, publish); err != nil {
		t.Fatalf("released capacity could not run next turn: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(manager.cfg.Root, "sessions", "ws-1", input.ConversationID, "turn.txt"))
	if err != nil || string(raw) != "two\n" {
		t.Fatalf("native prompt after rejection=%q %v", raw, err)
	}
}

func TestExistingNativeRuntimeAdmissionRejectionClearsBusy(t *testing.T) {
	manager := newRunAdmissionManager(t, 1, nil)
	first := runAdmissionRequest("admission-reuse", "first", "one")
	publish := func(api.Event) error { return nil }
	if err := manager.Run(t.Context(), "user-1", 7, first, publish); err != nil {
		t.Fatal(err)
	}
	second := first
	second.TurnID, second.Prompt = "second", "must-not-run"
	rejected := errors.New("admission rejected on reusable runtime")
	if err := manager.RunWithAdmission(t.Context(), "user-1", 7, second, func() (api.RunRequest, error) { return api.RunRequest{}, rejected }, publish); !errors.Is(err, rejected) {
		t.Fatalf("reused runtime admission=%v", err)
	}
	manager.mu.Lock()
	rt := manager.live[key(first.WorkspaceID, first.ConversationID)]
	busy := rt == nil || rt.busy
	manager.mu.Unlock()
	if busy {
		t.Fatal("rejected admission kept reusable native runtime busy")
	}
	third := first
	third.TurnID, third.Prompt = "third", "three"
	if err := manager.RunWithAdmission(t.Context(), "user-1", 7, third, func() (api.RunRequest, error) { return third, nil }, publish); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(manager.cfg.Root, "sessions", "ws-1", first.ConversationID, "turn.txt"))
	if err != nil || string(raw) != "one\nthree\n" {
		t.Fatalf("rejected turn entered native runtime: %q %v", raw, err)
	}
}

func TestCapacityWaitCancellationDoesNotCallAdmissionOrStartNativeProcess(t *testing.T) {
	manager := newRunAdmissionManager(t, 1, nil)
	first := runAdmissionRequest("capacity-holder", "first", "cancel")
	firstCtx, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	firstDone := make(chan error, 1)
	go func() { firstDone <- manager.Run(firstCtx, "user-1", 7, first, func(api.Event) error { return nil }) }()
	promptPath := filepath.Join(manager.cfg.Root, "sessions", "ws-1", first.ConversationID, "turn.txt")
	testSessionPollUntil(t, 3*time.Second, 5*time.Millisecond, func() bool {
		raw, err := os.ReadFile(promptPath)
		return err == nil && strings.Contains(string(raw), "cancel\n")
	}, func() {})
	if _, err := os.Stat(promptPath); err != nil {
		t.Fatalf("capacity holder did not start: %v", err)
	}
	second := runAdmissionRequest("capacity-waiter", "second", "must-not-run")
	secondCtx, cancelSecond := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancelSecond()
	admitted := false
	err := manager.RunWithAdmission(secondCtx, "user-1", 7, second, func() (api.RunRequest, error) {
		admitted = true
		return second, nil
	}, func(api.Event) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) || admitted {
		t.Fatalf("capacity wait bypassed cancellation: err=%v admitted=%v", err, admitted)
	}
	manager.mu.Lock()
	status := manager.state.Turns[turnKey(second.WorkspaceID, second.ConversationID, second.TurnID, "")].Status
	manager.mu.Unlock()
	if status != "canceled" {
		t.Fatalf("cancelled capacity wait persisted status=%q", status)
	}
	if _, err := os.Stat(filepath.Join(manager.cfg.Root, "sessions", "ws-1", second.ConversationID, "new-sessions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capacity waiter started process: %v", err)
	}
	cancelFirst()
	select {
	case <-firstDone:
	case <-time.After(3 * time.Second):
		t.Fatal("capacity holder did not stop")
	}
}

func TestNativeInputValidationRejectsInvalidModesAndAcceptsFrozenLocalCLI(t *testing.T) {
	manager := newRunAdmissionManager(t, 1, nil)
	base := runAdmissionRequest("validate-input", "turn", "one")
	for _, test := range []struct {
		name string
		edit func(*api.RunRequest)
	}{
		{"model", func(input *api.RunRequest) { input.Model.BaseURL = "file:///local" }},
		{"runtime", func(input *api.RunRequest) { input.RuntimeID = "missing" }},
		{"action mode", func(input *api.RunRequest) { input.ActionMode = "permissive" }},
		{"work mode", func(input *api.RunRequest) { input.WorkMode = "unknown" }},
		{"context boundary", func(input *api.RunRequest) { input.ContextBoundary = "yesterday" }},
		{"local CLI", func(input *api.RunRequest) { input.LocalCLI = &executionmanifest.LocalCLISelection{RuntimeID: "codex"} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := base
			test.edit(&input)
			called := false
			err := manager.RunWithAdmission(t.Context(), "user-1", 7, input, func() (api.RunRequest, error) {
				called = true
				return input, nil
			}, func(api.Event) error { return nil })
			if err == nil || called || len(manager.state.Turns) != 0 {
				t.Fatalf("invalid %s entered native admission: err=%v called=%v", test.name, err, called)
			}
		})
	}
	selected := &executionmanifest.LocalCLISelection{MachineID: "machine", ProfileID: "personal-login", ProfileRevision: "revision", RuntimeID: "codex"}
	validatedProfile := false
	local := newRunAdmissionManager(t, 1, func(_ context.Context, input api.RunRequest) ([]string, error) {
		validatedProfile = input.Model.Protocol == "local_cli" && input.Model.ModelID == selected.ModelID
		return nil, nil
	})
	input := base
	input.MemberID, input.LocalCLI, input.Model = "member", selected, api.Model{}
	rejected := errors.New("stop before native start")
	if err := local.RunWithAdmission(t.Context(), "user-1", 7, input, func() (api.RunRequest, error) { return api.RunRequest{}, rejected }, func(api.Event) error { return nil }); !errors.Is(err, rejected) || !validatedProfile {
		t.Fatalf("frozen local CLI selection was not validated: %v profile=%v", err, validatedProfile)
	}
}
