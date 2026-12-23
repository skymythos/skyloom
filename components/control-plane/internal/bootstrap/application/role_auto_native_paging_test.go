package application

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type nativeRootPagedCatalog struct {
	*threadMainCatalog
	details map[string]workspaceagent.ConversationDetail
	slow    string
	cancels []string
}

func (c *nativeRootPagedCatalog) GetConversation(ctx context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	if id == c.slow {
		c.slow = ""
		<-ctx.Done()
		return workspaceagent.ConversationDetail{}, ctx.Err()
	}
	if detail, ok := c.details[id]; ok {
		return detail, nil
	}
	return c.threadMainCatalog.GetConversation(ctx, p, ws, id)
}

type nativeRootPagedReclaimer struct {
	a       *roleAutoRuntime
	catalog *nativeRootPagedCatalog
}

func (r nativeRootPagedReclaimer) InspectRegisteredTurn(ctx context.Context, ref conversationworkspace.RegisteredTurn) (api.TurnExecution, error) {
	if _, err := r.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return api.TurnExecution{}, err
	}
	turn := r.catalog.details[ref.ConversationID].Turns[0]
	return api.TurnExecution{UserID: ref.OwnerUserID, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: turn.ID, Status: string(turn.Status), Revision: turn.Revision, RuntimeGeneration: ref.Generation}, nil
}

func (r nativeRootPagedReclaimer) CancelRegisteredTurn(ctx context.Context, ref conversationworkspace.RegisteredTurn, _ uint64) error {
	if _, err := r.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return err
	}
	r.catalog.cancels = append(r.catalog.cancels, ref.RootID)
	detail := r.catalog.details[ref.ConversationID]
	detail.Turns[0].Status = workspaceagent.TurnCanceled
	r.catalog.details[ref.ConversationID] = detail
	return nil
}

func (r nativeRootPagedReclaimer) WaitRegisteredTurnStopped(ctx context.Context, ref conversationworkspace.RegisteredTurn) (api.TurnStopped, error) {
	if _, err := r.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return api.TurnStopped{}, err
	}
	return api.TurnStopped{Stopped: true, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, RuntimeGeneration: ref.Generation, Status: "canceled"}, nil
}

func seedNativeRootPages(t *testing.T, a *roleAutoRuntime, chat *threadMainCatalog, p identity.Principal, original collaborationrun.Root) ([]collaborationrun.Root, *nativeRootPagedCatalog) {
	t.Helper()
	parent := chat.parent
	parent.Turns = append([]workspaceagent.Turn(nil), parent.Turns...)
	parent.Turns[0].Status = workspaceagent.TurnRunning
	catalog := &nativeRootPagedCatalog{threadMainCatalog: chat, details: map[string]workspaceagent.ConversationDetail{parent.Conversation.ID: parent}}
	roots := []collaborationrun.Root{original}
	for i := 1; i <= collaborationrun.NativeRootBatchSize; i++ {
		conversation, source := fmt.Sprintf("native-page-main-%03d", i), fmt.Sprintf("native-page-source-%03d", i)
		chat.parent = parent
		chat.parent.Conversation.ID = conversation
		chat.parent.Turns = append([]workspaceagent.Turn(nil), parent.Turns...)
		chat.parent.Messages = append([]workspaceagent.Message(nil), parent.Messages...)
		chat.parent.Turns[0].ID, chat.parent.Turns[0].ConversationID = source, conversation
		chat.parent.Messages[0].TurnID, chat.parent.Messages[0].ConversationID = source, conversation
		root, err := a.service.OpenRoot(t.Context(), p, collaborationrun.OpenRootRequest{Proof: collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: original.WorkspaceID, ConversationID: conversation, TurnID: source}, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: conversation})
		if err != nil {
			t.Fatal(err)
		}
		if err = a.bindNativeTurn(t.Context(), p, root, source); err != nil {
			t.Fatal(err)
		}
		catalog.details[conversation] = chat.parent
		roots = append(roots, root)
	}
	chat.parent = parent
	sort.Slice(roots, func(i, j int) bool { return roots[i].ID < roots[j].ID })
	for i, root := range roots[:len(roots)-1] {
		if i%2 == 0 {
			if _, err := a.repo.SetPaused(t.Context(), root.ID, p.SubjectID, root.Revision, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	return roots, catalog
}

func TestNativeRootPagedReconciliationReachesStoppedMotherBeyond100LiveRoots(t *testing.T) {
	t.Parallel()
	a, chat, p, root, _ := newThreadMainFixture(t)
	roots, catalog := seedNativeRootPages(t, a, chat, p, root)
	tail := roots[len(roots)-1]
	if _, _, err := a.repo.RequestStop(t.Context(), tail.ID, collaborationrun.StopCancel, "tail stop"); err != nil {
		t.Fatal(err)
	}
	a.conversations, a.reclamation = catalog, nativeRootPagedReclaimer{a: a, catalog: catalog}
	catalog.slow = roots[0].ConversationID
	check, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err := a.reconcileNativeRoots(check)
	cancel()
	if err == nil || a.nativeRootCursor != roots[0].ID {
		t.Fatal("slow first mother reset the cursor", a.nativeRootCursor, err)
	}
	if err = a.reconcileNativeRoots(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(catalog.cancels) != 1 || catalog.cancels[0] != tail.ID || a.nativeRootCursor != tail.ID {
		t.Fatal("tail mother was starved", catalog.cancels, a.nativeRootCursor)
	}
	for range 3 {
		if err = a.reconcileNativeRoots(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	finished, err := a.repo.GetRoot(t.Context(), tail.ID)
	if err != nil || finished.State != collaborationrun.RootCancelled {
		t.Fatal("stopped tail mother was never drained", finished, err)
	}
}
