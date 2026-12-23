package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestTypedRunAndPermissionPreserveIdentityFenceReplayAndDelivery(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "owner", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := api.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn", RuntimeID: "codex", RuntimeGeneration: 7, Model: api.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "model"}, Prompt: "permission", ActionMode: "confirm_each"}
	for _, caller := range []struct {
		owner      string
		generation uint64
	}{{"other", 7}, {"owner", 6}} {
		if err := manager.Run(t.Context(), caller.owner, caller.generation, input, func(api.Event) error { t.Error("unauthorized event"); return nil }); err == nil {
			t.Fatal("unauthorized run accepted")
		}
	}
	if len(manager.state.Turns) != 0 {
		t.Fatal("unauthorized call mutated ledger")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan api.Event, 64)
	done := make(chan error, 1)
	go func() {
		done <- manager.Run(ctx, "owner", 7, input, func(event api.Event) error { events <- event; return nil })
	}()
	var permission *api.Permission
	var recorded []api.Event
	for permission == nil {
		select {
		case event := <-events:
			recorded = append(recorded, event)
			if event.Kind == "permission" {
				permission = event.Permission
			}
		case err := <-done:
			t.Fatalf("run ended before permission: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	response := api.PermissionResponse{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID, RequestID: permission.ID, OptionID: "once", RuntimeGeneration: 7}
	if err := manager.Permission(ctx, "other", 7, response); err == nil {
		t.Fatal("spoofed permission accepted")
	}
	if err := manager.Permission(ctx, "owner", 6, response); err == nil {
		t.Fatal("stale permission accepted")
	}
	wrong := response
	wrong.WorkspaceID = "different"
	if err := manager.Permission(ctx, "owner", 7, wrong); err == nil {
		t.Fatal("cross workspace permission accepted")
	}
	if err := manager.Permission(ctx, "owner", 7, response); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(events)
	for event := range events {
		recorded = append(recorded, event)
	}
	if recorded[len(recorded)-1].Kind != "completed" {
		t.Fatalf("last event=%+v", recorded[len(recorded)-1])
	}
	if err := manager.Permission(ctx, "owner", 7, response); err == nil {
		t.Fatal("duplicate permission accepted")
	}
	var replay []api.Event
	if err := manager.Run(ctx, "owner", 7, input, func(event api.Event) error { replay = append(replay, event); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(replay) != len(recorded) {
		t.Fatalf("replay %d != %d", len(replay), len(recorded))
	}
	want := errors.New("consumer disconnected")
	if err := manager.Run(ctx, "owner", 7, input, func(api.Event) error { return want }); !errors.Is(err, want) {
		t.Fatalf("delivery error=%v", err)
	}
	prompt, err := os.ReadFile(filepath.Join(root, "sessions", "workspace", "conversation", "turn.txt"))
	if err != nil || string(prompt) != "permission\n" {
		t.Fatalf("replay invoked native process: %q %v", prompt, err)
	}
}
