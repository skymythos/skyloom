package development

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestGroupEnvironmentRequiresExplicitIdentityAndGeneration(t *testing.T) {
	t.Parallel()
	base := map[string]string{"FUSION_GROUP_SANDBOX_ID": "group-a", "FUSION_GROUP_SANDBOX_ENVIRONMENT_ID": "environment-a", "FUSION_RUNTIME_GENERATION": "7"}
	lookup := func(key string) (string, bool) { value, ok := base[key]; return value, ok }
	cfg, err := groupEnvironment(lookup)
	if err != nil || cfg.generation != 7 || cfg.root != "/workspace/.fusion/group-executors" || cfg.workdir != "/workspace/group" {
		t.Fatalf("configuration: %+v %v", cfg, err)
	}
	for key, original := range base {
		for _, value := range []string{"", "../invalid", "a,b"} {
			base[key] = value
			if _, err := groupEnvironment(lookup); err == nil {
				t.Fatalf("invalid %s accepted", key)
			}
		}
		delete(base, key)
		if _, err := groupEnvironment(lookup); err == nil {
			t.Fatalf("missing %s accepted", key)
		}
		base[key] = original
	}
}

func TestGroupSnapshotsRetainRealActorBinding(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	snapshot := gc.Snapshot{GroupChatID: "group-a", TopicID: "topic", Generation: "log", AudienceRevision: 1, ProjectionScope: "public", HistoryFrom: 1, CutoffSeq: 1, Messages: []gc.Event{{MessageID: "message", Seq: 1, Revision: 1, Text: "shared", Digest: gc.Digest([]byte("shared"))}}}
	snapshot.Digest = gc.SnapshotDigest(snapshot)
	snapshot.SnapshotID = snapshot.Digest
	for _, user := range []string{"alice", "bob"} {
		prepareGroupConversation(t, host, user)
		ctx := groupIncoming(t.Context(), user)
		operation := &api.GroupContextOperation{Binding: gc.Binding{OwnerID: user, ConsumerID: "conversation", RuntimeGeneration: "7"}, Snapshot: &snapshot, SnapshotID: snapshot.SnapshotID}
		request := &api.Request{Operation: "group-context.apply", WorkspaceID: "workspace", ConversationID: "conversation", GroupContext: operation}
		response, err := host.Call(ctx, request)
		if err != nil || response.Error != "" {
			t.Fatalf("apply: %v %+v", err, response)
		}
		var ack gc.Ack
		if json.Unmarshal(response.Data, &ack) != nil || ack.OwnerID != user || ack.GroupChatID != "group-a" {
			t.Fatalf("actor binding lost: %+v", ack)
		}
		request.Operation, request.TurnID = "group-context.freeze", "turn"
		response, err = host.Call(ctx, request)
		if err != nil || response.Error != "" {
			t.Fatalf("freeze: %v %+v", err, response)
		}
		operation.Binding.OwnerID = "group-a"
		response, err = host.Call(ctx, request)
		if err == nil && response.Error == "" {
			t.Fatal("group model subject accepted")
		}
	}
}

func TestGroupCloseCancelsActorInitialization(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	started := make(chan struct{})
	host.cfg.sessions.NativeFactory = func(string) (port.Driver, error) {
		close(started)
		<-host.ctx.Done()
		return nil, host.ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		_, _, _, err := host.actor(t.Context(), "alice")
		result <- err
	}()
	<-started
	host.Close()
	if err := <-result; err == nil {
		t.Fatal("initialization survived group close")
	}
	if len(host.actors) != 0 {
		t.Fatal("failed actor remained registered")
	}
}

func TestGroupActorRejectsSymlinkAndCanceledAdmission(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(host.cfg.root, "alice")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := host.actor(t.Context(), "alice"); err == nil {
		t.Fatal("symlink actor accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, err := host.actor(ctx, "bob"); err == nil {
		t.Fatal("canceled request created actor")
	}
	if len(host.actors) != 0 {
		t.Fatal("failed initialization retained actor")
	}
}
