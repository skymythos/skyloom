package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestProbeStartupHonorsCancellationBeforeCreatingMetadata(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := newTestManagerContext(ctx, Config{Root: root, OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled probe started: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, ".agent-sessions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled probe created metadata: %v", err)
	}
	if _, err = openMetadataArchive(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("archive startup ignored cancellation: %v", err)
	}
}

func TestCancelledTurnStillPersistsFailureAndArchivedDeduplication(t *testing.T) {
	t.Parallel()
	cfg := Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}}
	m, err := newTestManagerContext(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	archivedID := turnKey("ws", "chat", "old")
	m.state.Turns[archivedID] = &turn{WorkspaceID: "ws", ConversationID: "chat", TurnID: "old", Status: "pruned"}
	current := &turn{WorkspaceID: "ws", ConversationID: "chat", TurnID: "current", Status: "running"}
	m.state.Turns[turnKey("ws", "chat", "current")] = current
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m.finish(ctx, current, "failed", func(event native.Event) error {
		event.Sequence = 1
		if err := m.appendTurnEvent(current, event); err != nil {
			return err
		}
		current.Events = append(current.Events, event)
		return nil
	}, native.Event{Kind: "failed", ErrorCode: "cancelled"})
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := newTestManagerContext(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	failed, err := restored.lookupTurnLocked(t.Context(), turnKey("ws", "chat", "current"))
	if err != nil || failed == nil || failed.Status != "failed" || len(failed.Events) != 1 || failed.Events[0].ErrorCode != "cancelled" {
		t.Fatalf("cancelled turn lost its durable outcome: %+v %v", failed, err)
	}
	archived, err := restored.lookupTurnLocked(t.Context(), archivedID)
	if err != nil || archived == nil || archived.Events[0].ErrorCode != "replay_expired" {
		t.Fatalf("cancellation lost archived deduplication: %+v %v", archived, err)
	}
}
