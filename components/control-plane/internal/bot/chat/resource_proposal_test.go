package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestResourceProposalOriginAndLimits(t *testing.T) {
	repo := chattest.NewMemoryProposalRepository()
	service, _ := workspaceagent.NewProposalService(repo)
	tool, _ := workspaceagent.NewAuthorizedProposalTool(service, "conv", "turn", "ws", "user")
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}})
	in := workspaceagent.ResourceProposalInput{Summary: "draft", ResourceKind: "flow", Scope: "workspace", Source: "kind: Flow"}
	first, err := tool.ProposeResource(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	var payload workspaceagent.ResourceProposalInput
	if json.Unmarshal(first.Payload, &payload) != nil || payload.DraftID != first.ID || payload.BaseRevision != 0 {
		t.Fatalf("invalid origin: %s", first.Payload)
	}
	in.DraftID, in.BaseRevision = first.ID, 2
	second, err := tool.ProposeResource(ctx, in)
	if err != nil || second.ID == first.ID {
		t.Fatalf("subsequent candidate: %+v %v", second, err)
	}
	stored, err := repo.GetProposal(ctx, "user", "ws", second.ID)
	if err != nil || stored.ConversationID != "conv" {
		t.Fatalf("candidate not restored: %+v %v", stored, err)
	}
	other, _ := workspaceagent.NewAuthorizedProposalTool(service, "other", "turn", "ws", "user")
	if _, err = other.ProposeResource(ctx, in); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("cross conversation: %v", err)
	}
	in.ResourceKind = "skill"
	if _, err = tool.ProposeResource(ctx, in); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("cross kind: %v", err)
	}
	in.ResourceKind, in.DraftID, in.BaseRevision = "flow", "", 0
	for _, bad := range []workspaceagent.ResourceProposalInput{{Summary: "draft", ResourceKind: "mcp", Scope: "workspace"}, {Summary: "draft", ResourceKind: "other", Scope: "workspace"}, {Summary: "draft", ResourceKind: "flow", Scope: "self"}, {Summary: "draft", ResourceKind: "flow", Scope: "workspace", Source: strings.Repeat("a", 32<<10+1)}, {Summary: "draft", ResourceKind: "flow", Scope: "workspace", BaseRevision: 1}} {
		if _, err = tool.ProposeResource(ctx, bad); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid input accepted: %+v %v", bad, err)
		}
	}
	if _, err = tool.ProposeResource(context.Background(), in); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("missing identity: %v", err)
	}
}

func TestResourceProposalParentAndTerminalOrigins(t *testing.T) {
	repo := chattest.NewMemoryProposalRepository()
	service, _ := workspaceagent.NewProposalService(repo)
	tool, _ := workspaceagent.NewAuthorizedProposalTool(service, "conv", "turn", "ws", "user")
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}})
	makeInput := func(kind string) workspaceagent.ResourceProposalInput {
		return workspaceagent.ResourceProposalInput{Summary: "candidate", ResourceKind: kind, Scope: "workspace"}
	}
	for _, pair := range [][2]string{{"employee", "skill"}, {"managed_agent", "skill"}, {"employee", "mcp"}, {"managed_agent", "worknode"}, {"flow", "worknode"}, {"flow", "skill"}, {"skill", "mcp"}} {
		parent, err := tool.ProposeResource(ctx, makeInput(pair[0]))
		if err != nil {
			t.Fatal(err)
		}
		child := makeInput(pair[1])
		child.ParentDraftID = parent.ID
		draft, err := tool.ProposeResource(ctx, child)
		allowed := workspaceagent.ValidResourceParent(pair[0], pair[1])
		if allowed && err != nil || !allowed && !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("%v: %v", pair, err)
		}
		if !allowed {
			continue
		}
		changed := child
		changed.DraftID = draft.ID
		changed.ParentDraftID = ""
		if _, err = tool.ProposeResource(ctx, changed); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("parent erased: %v", err)
		}
		_, _, err = repo.DecideProposal(ctx, "user", "ws", parent.ID, workspaceagent.ProposalReject, 1, "reject", service.NowForTest()())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tool.ProposeResource(ctx, child); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("terminal parent: %v", err)
		}
		if _, err = tool.ProposeResource(ctx, workspaceagent.ResourceProposalInput{Summary: "candidate", ResourceKind: pair[0], Scope: "workspace", DraftID: parent.ID}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("terminal origin: %v", err)
		}
	}
}
