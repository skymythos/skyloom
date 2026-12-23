package skybotpersonal

import (
	"errors"
	"testing"
	"time"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
)

func refreshPersonalFixture(t *testing.T, store *Store, device Device) (string, resource.Resource) {
	t.Helper()
	id := resource.NativeModelID("claude-subscription", "sonnet")
	entry := resource.Resource{ID: "claude-subscription", Provider: "claude", AuthMode: "subscription", State: "configured", Usage: resource.Usage{State: "unknown"}}
	if _, err := store.RequestConnection(t.Context(), "alice", KindRefresh); err != nil {
		t.Fatal(err)
	}
	job, err := store.Claim(t.Context(), device.Token)
	if err != nil || job == nil || job.Kind != KindRefresh {
		t.Fatalf("refresh claim: %+v %v", job, err)
	}
	completion := Completion{OK: true, Connected: true, Models: []Model{{ID: id, DisplayName: "Sonnet", ResourceID: entry.ID, Runtimes: []string{RuntimeClaude}}}, Resources: []resource.Resource{entry}}
	if err := store.Complete(t.Context(), device.Token, job.ID, completion); err != nil {
		t.Fatal(err)
	}
	return id, entry
}

func TestPostgresNativeResourcesStayPersonalAndUseExactRuntime(t *testing.T) {
	store := openStore(t)
	device := pairDevice(t, store, "alice")
	if _, err := store.Claim(t.Context(), device.Token); err != nil {
		t.Fatal(err)
	}
	id, _ := refreshPersonalFixture(t, store, device)
	if err := store.CheckModel(t.Context(), "alice", UsageChat, RuntimeClaude, id); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckModel(t.Context(), "alice", UsageChat, RuntimePi, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("runtime mismatch: %v", err)
	}
	if err := store.CheckModel(t.Context(), "alice", "automation", RuntimeClaude, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("automation admitted: %v", err)
	}
	other, err := store.Status(t.Context(), "bob")
	if err != nil || len(other.Resources) > 0 || len(other.Models) > 0 {
		t.Fatalf("cross-user data: %+v %v", other, err)
	}
	for _, ws := range []string{"workspace-a", "workspace-b"} {
		job, err := store.Submit(t.Context(), "alice", Inference{Usage: UsageChat, Runtime: RuntimeClaude, Model: id, Prompt: "hello", WorkspaceID: ws})
		if err != nil || job.ID == "" {
			t.Fatalf("same user %s: %+v %v", ws, job, err)
		}
	}
}

func TestPostgresUsageReceiptsAndDisconnectPreserveNativeResources(t *testing.T) {
	store := openStore(t)
	device := pairDevice(t, store, "alice")
	if _, err := store.Claim(t.Context(), device.Token); err != nil {
		t.Fatal(err)
	}
	id, entry := refreshPersonalFixture(t, store, device)
	_, err := store.Submit(t.Context(), "alice", Inference{Usage: UsageChat, Runtime: RuntimeClaude, Model: id, Prompt: "hello", WorkspaceID: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.Claim(t.Context(), device.Token)
	if err != nil || job == nil {
		t.Fatalf("claim: %+v %v", job, err)
	}
	now := time.Now().UTC()
	entry.Usage = resource.Usage{State: "available", Source: "claude-code", UpdatedAt: &now, Windows: []resource.Window{{ID: "five_hour", UsedPercentage: 0, ResetsAt: now.Add(time.Hour)}}}
	if err := store.Complete(t.Context(), device.Token, job.ID, Completion{OK: true, Reply: "done", Resources: []resource.Resource{entry}}); err != nil {
		t.Fatal(err)
	}
	status, err := store.Status(t.Context(), "alice")
	if err != nil || len(status.Resources) != 1 || status.Resources[0].Usage.State != "available" || len(status.Models) != 1 {
		t.Fatalf("usage receipt: %+v %v", status, err)
	}
	if _, err := store.RequestConnection(t.Context(), "alice", KindDisconnect); err != nil {
		t.Fatal(err)
	}
	status, err = store.Status(t.Context(), "alice")
	if err != nil || !status.Connected || len(status.Models) != 1 || len(status.Resources) != 1 {
		t.Fatalf("native connection cleared: %+v %v", status, err)
	}
}
