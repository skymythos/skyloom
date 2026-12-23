package collaboration_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

type stubMemberResumeTransport struct {
	session collaboration.Session
	claims  []agentconversationv1.MemberInvocationResumeClaim
}

func (t *stubMemberResumeTransport) CallAgentConversation(_ context.Context, user string, q agentconversationv1.Request) (agentconversationv1.Response, error) {
	switch q.Operation {
	case agentconversationv1.OperationMemberInvocationResumeClaim:
		raw, _ := json.Marshal(t.claims)
		return agentconversationv1.Response{Data: raw}, nil
	case "members.get":
		return agentconversationv1.Response{Data: collaboration.LocalSession(t.session)}, nil
	case "members.update":
		var next collaboration.Session
		_ = collaboration.RestoreSession(q.Collaboration.Value, &next)
		t.session = next
		return agentconversationv1.Response{Data: collaboration.LocalSession(next)}, nil
	default:
		return agentconversationv1.Response{}, errors.New("unexpected operation: " + q.Operation)
	}
}

type stubResumeInvoker struct {
	invokes    []collaboration.InvokeInput
	reconciles []collaboration.InvokeInput
}

func (i *stubResumeInvoker) Invoke(_ context.Context, _ identity.Principal, _ collaboration.AgentLock, in collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	i.invokes = append(i.invokes, in)
	return collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: managedrole.ExecutionID(in.InvocationID)}, nil
}

func (i *stubResumeInvoker) Reconcile(_ context.Context, _ identity.Principal, _ collaboration.AgentLock, in collaboration.InvokeInput) (collaboration.ReconcileState, error) {
	i.reconciles = append(i.reconciles, in)
	return collaboration.ReconcileRunning, nil
}

func TestServiceReconcileMemberResumesReauthorizesAndInvokesFresh(t *testing.T) {
	t.Parallel()
	principal := identity.Principal{SubjectID: "user-1", Status: identity.UserActive, WorkspaceIDs: []string{"ws-1"}}
	execID := managedrole.ExecutionID("inv-1")
	session := collaboration.Session{
		ID: "member-1", WorkspaceID: "ws-1", ConversationID: "conv-1", UserID: "user-1",
		Status: collaboration.SessionWorking, Revision: 2,
		LastInvocationID: "inv-1", LastInvocationTurnID: "turn-1", ExecutionID: execID,
		LastInstruction: "继续审查代码",
		ExecutionTarget: &collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud, OwnerID: "user-1", EnvironmentID: "env-1", Generation: 7},
		Agent: collaboration.AgentLock{
			AssetID: "agent-1", ReleaseID: "rel-1", ReleaseDigest: "sha256:rel",
			WorkspaceID: "ws-1", ExecutionKind: assetlibrary.AgentExecutionManagedRole,
			ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: "审查", CapabilityRefs: []assetlibrary.ManagedCapabilityReference{}},
		},
	}
	transport := &stubMemberResumeTransport{
		session: session,
		claims: []agentconversationv1.MemberInvocationResumeClaim{{
			InvocationID: "inv-1", ExecutionID: execID, WorkspaceID: "ws-1",
			ConversationID: "conv-1", ParentTurnID: "turn-1", MemberID: "member-1", Fence: 1,
		}},
	}
	repo := &collaboration.LocalRepository{Transport: transport}
	invoker := &stubResumeInvoker{}
	service, err := collaboration.New(collaboration.Config{
		Repository:          repo,
		Marketplace:         testMarketplace{},
		Conversations:       testConversationAuthorizer{owner: "user-1", workspace: "ws-1"},
		Invoker:             invoker,
		ManagedCapabilities: testManagedCapabilities{},
	})
	if err != nil {
		t.Fatal(err)
	}
	attachRoleMemory(t, service, principal)
	if err = service.ReconcileMemberResumes(t.Context(), principal); err != nil {
		t.Fatal(err)
	}
	if len(invoker.invokes) != 1 || invoker.invokes[0].ExecutionID != "" || invoker.invokes[0].InvocationID != "inv-1" || invoker.invokes[0].TurnID != "turn-1" {
		t.Fatalf("unexpected invokes=%+v", invoker.invokes)
	}
	if invoker.invokes[0].ExecutionTarget == nil || invoker.invokes[0].ExecutionTarget.EnvironmentID != "env-1" {
		t.Fatalf("expected preserved ExecutionTarget, got %+v", invoker.invokes[0].ExecutionTarget)
	}

	// Revoked workspace permission must cancel & never invoke
	revoked := identity.Principal{SubjectID: "user-1", Status: identity.UserActive, WorkspaceIDs: []string{}}
	invoker.invokes = nil
	if err = service.ReconcileMemberResumes(t.Context(), revoked); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on revoked workspace, got %v", err)
	}
	if len(invoker.invokes) != 0 || len(invoker.reconciles) != 1 {
		t.Fatalf("revoked resume must cancel without starting: invokes=%d reconciles=%d", len(invoker.invokes), len(invoker.reconciles))
	}
}

type testManagedCapabilities struct{}

func (testManagedCapabilities) ValidateManagedRoleCapabilities(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
	return nil
}

type testMarketplace struct{ collaboration.Marketplace }

type testConversationAuthorizer struct {
	owner, workspace string
}

func (a testConversationAuthorizer) AuthorizeRoleAgentConversation(_ context.Context, p identity.Principal, ws, _ string) error {
	if p.SubjectID != a.owner || ws != a.workspace || !p.CanAccessWorkspace(ws) {
		return collaboration.ErrForbidden
	}
	return nil
}
