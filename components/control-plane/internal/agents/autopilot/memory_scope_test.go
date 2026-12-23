package autopilot_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func TestResolveMemoryChainPrivacyFirewall(t *testing.T) {
	directPrivate := autopilot.ResolveMemoryChain(autopilot.ManagedAgent{
		ID:          "ap-1",
		WorkspaceID: "ws-1",
		SourceMode:  autopilot.SourceModeDirect,
		Memory:      autopilot.MemoryPolicy{KeepPerUserHistory: true},
	}, "alice", "conv-1", false, false)
	var hasPersonal bool
	for _, m := range directPrivate.Mounts {
		if m.Scope.Kind == "personal" {
			hasPersonal = true
		}
	}
	if !hasPersonal {
		t.Fatalf("expected personal base for direct private mode, got %+v", directPrivate.Mounts)
	}

	externalChain := autopilot.ResolveMemoryChain(autopilot.ManagedAgent{
		ID:            "ap-1",
		WorkspaceID:   "ws-1",
		SourceMode:    autopilot.SourceModeEmployee,
		EmployeeRefID: "emp-9",
		Memory:        autopilot.MemoryPolicy{KeepPerUserHistory: true},
	}, "alice", "conv-ext", true, true)
	for _, m := range externalChain.Mounts {
		if m.Scope.Kind == "personal" {
			t.Fatalf("external/multi-user autopilot leaked personal base: %+v", m)
		}
	}
	if externalChain.Writable.Kind != "autopilot" || externalChain.Writable.Agent != "ap-1" {
		t.Fatalf("expected independent agent scope, got %+v", externalChain.Writable)
	}
	if externalChain.Writable.AudienceKind != "group" || externalChain.Writable.Owner != "workspace:ws-1" {
		t.Fatalf("expected workspace-owned group writable scope, got %+v", externalChain.Writable)
	}

	imDirectKeepA := autopilot.ResolveMemoryChain(autopilot.ManagedAgent{
		ID:          "ap-1",
		WorkspaceID: "ws-1",
		SourceMode:  autopilot.SourceModeEmployee,
		Memory:      autopilot.MemoryPolicy{KeepPerUserHistory: true},
	}, "user-alice", "sess-1", true, false)
	imDirectKeepB := autopilot.ResolveMemoryChain(autopilot.ManagedAgent{
		ID:          "ap-1",
		WorkspaceID: "ws-1",
		SourceMode:  autopilot.SourceModeEmployee,
		Memory:      autopilot.MemoryPolicy{KeepPerUserHistory: true},
	}, "user-alice", "sess-2", true, false)
	if imDirectKeepA.Writable != imDirectKeepB.Writable || imDirectKeepA.Writable.AudienceKind != "direct_user" {
		t.Fatalf("expected stable direct_user scope across 1:1 sessions: %+v vs %+v", imDirectKeepA.Writable, imDirectKeepB.Writable)
	}
	for _, m := range imDirectKeepA.Mounts {
		if m.Scope.Kind == "personal" {
			t.Fatalf("1:1 external IM must not mount root personal base: %+v", m)
		}
	}

	schedGroupChain := autopilot.ResolveMemoryChain(autopilot.ManagedAgent{
		ID:          "ap-1",
		WorkspaceID: "ws-1",
		SourceMode:  autopilot.SourceModeEmployee,
		Memory:      autopilot.MemoryPolicy{KeepPerUserHistory: true},
	}, "", "grp-9", true, true)
	if imDirectKeepA.Mounts[1].Scope != schedGroupChain.Mounts[1].Scope {
		t.Fatalf("expected identical shared/workspace mount across 1:1 user and scheduled group run: %+v vs %+v", imDirectKeepA.Mounts[1].Scope, schedGroupChain.Mounts[1].Scope)
	}
}

func TestCreateSessionInjectsFirewallScopedMemory(t *testing.T) {
	t.Parallel()
	st := autopilot.NewMemoryStore()
	orch := newFakeOrch()
	var seenChain store.ReadChain
	svc := &autopilot.Service{
		Store: st,
		Orch:  orch,
		MemoryRecall: func(_ context.Context, chain store.ReadChain, query string) string {
			seenChain = chain
			return "<memory_context>always run tests</memory_context>"
		},
	}
	owner := memberPrincipal("owner-1", "ws-1", iam.WorkspaceMember)
	ag := validAgent("ws-1")
	ag.Memory.KeepPerUserHistory = true
	saved, err := svc.SaveAgent(t.Context(), owner, ag, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", saved.ID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateSession(t.Context(), "ws-1", saved.ID, "owner-1", autopilot.CreateSessionInput{
		Channel:        "lark",
		CallerID:       "ext-user",
		InitialMessage: "check release",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range seenChain.Mounts {
		if m.Scope.Kind == "personal" {
			t.Fatalf("lark channel leaked personal base: %+v", m)
		}
	}
	if !strings.Contains(orch.lastSubmitted.Nodes[0].Prompt, "<memory_context>always run tests</memory_context>") {
		t.Fatalf("expected memory context in launched prompt: %q", orch.lastSubmitted.Nodes[0].Prompt)
	}
}
