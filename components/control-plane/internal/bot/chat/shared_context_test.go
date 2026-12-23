package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"strings"
	"testing"
)

type forbiddenPrivateMemory struct{ calls int }

func (m *forbiddenPrivateMemory) GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error) {
	m.calls++
	return personalmemory.Snapshot{}, errors.New("private memory must not be read")
}
func TestSharedTurnDoesNotAssembleOrReadPersonalMemory(t *testing.T) {
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	shared := func(context.Context, identity.Principal, string, string) (bool, error) { return true, nil }
	// contexts 为 nil：群通路必须完全跳过个人快照创建。
	app := &workspaceagent.Application{IsSharedConversation: shared}
	ctx, err := app.TurnContextForTest(t.Context(), p, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a"}, workspaceagent.AssembleContextRequest{})
	if err != nil || ctx.SnapshotID != workspaceagent.SharedContextSnapshotID || ctx.Summary != "" {
		t.Fatalf("group context: %+v %v", ctx, err)
	}
	preparer := newPreparerFixture(t, &preparerTransport{}, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	memory := &forbiddenPrivateMemory{}
	(*preparer.MemoryPtrForTest()) = memory
	preparer.IsSharedConversation = shared
	request := preparerAcceptRequest(true)
	request.Turn.PersonalMemorySnapshotID, request.Turn.PersonalMemorySnapshotSHA256 = ctx.SnapshotID, ctx.SHA256
	run, err := preparer.Prepare(t.Context(), request)
	if err != nil || memory.calls != 0 || strings.Contains(run.Context, "memory-a") {
		t.Fatalf("group preparation leaked personal context: calls=%d err=%v", memory.calls, err)
	}
	request.Turn.PersonalMemorySnapshotID = "personal-snapshot"
	if _, err = preparer.Prepare(t.Context(), request); !errors.Is(err, workspaceagent.ErrInvalid) || memory.calls != 0 {
		t.Fatalf("shared context accepted private snapshot: %v", err)
	}
	request.Turn.PersonalMemorySnapshotID = workspaceagent.SharedContextSnapshotID
	preparer.IsSharedConversation = func(context.Context, identity.Principal, string, string) (bool, error) { return false, nil }
	if _, err = preparer.Prepare(t.Context(), request); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("private context accepted shared marker: %v", err)
	}
}
