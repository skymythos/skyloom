package ideaccess

import (
	"errors"
	"testing"
	"time"
)

func TestMultipleObserversShareAttemptButOnlyOneControls(t *testing.T) {
	manager := New(time.Minute)
	scope := Scope{WorkspaceID: "workspace-1", TaskID: "task-1", RuntimeGeneration: 3, WorkNodeID: "code", Attempt: 2}
	alice, err := manager.Acquire(scope, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := manager.Acquire(scope, "bob")
	if err != nil {
		t.Fatal(err)
	}
	alice, err = manager.AcquireControl(alice.ID, "alice", false)
	if err != nil || alice.Mode != "control" {
		t.Fatalf("alice control = %#v, %v", alice, err)
	}
	if _, err = manager.AcquireControl(bob.ID, "bob", false); !errors.Is(err, ErrControlHeld) {
		t.Fatalf("bob acquire error = %v", err)
	}
	bob, err = manager.AcquireControl(bob.ID, "bob", true)
	if err != nil || bob.Mode != "control" {
		t.Fatalf("bob takeover = %#v, %v", bob, err)
	}
	if _, err = manager.Validate(scope, alice.ID, "alice", true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("old controller validate = %v", err)
	}
	if current, err := manager.Validate(scope, alice.ID, "alice", false); err != nil || current.ControlUser != "bob" {
		t.Fatalf("alice observer after takeover = %#v, %v", current, err)
	}
}

func TestLeaseFencesScopeGenerationAndExpires(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	manager := New(time.Minute)
	manager.now = func() time.Time { return now }
	scope := Scope{WorkspaceID: "workspace-1", TaskID: "task-1", RuntimeGeneration: 3, WorkNodeID: "code", Attempt: 1}
	lease, _ := manager.Acquire(scope, "alice")
	stale := scope
	stale.RuntimeGeneration = 2
	if _, err := manager.Validate(stale, lease.ID, "alice", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("stale generation validate = %v", err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := manager.Validate(scope, lease.ID, "alice", false); !errors.Is(err, ErrLeaseNotFound) {
		t.Fatalf("expired lease validate = %v", err)
	}
}

func TestDefaultControlLeaseIsShortAndHeartbeatRenewsIt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	manager := New(0)
	manager.now = func() time.Time { return now }
	scope := Scope{WorkspaceID: "workspace-1", TaskID: "task-1", RuntimeGeneration: 3, WorkNodeID: "code", Attempt: 1}
	lease, err := manager.Acquire(scope, "alice")
	if err != nil {
		t.Fatal(err)
	}
	lease, err = manager.AcquireControl(lease.ID, "alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := lease.ExpiresAt.Sub(now); got != DefaultControlTTL {
		t.Fatalf("default control TTL = %s, want %s", got, DefaultControlTTL)
	}
	now = now.Add(10 * time.Second)
	renewed, err := manager.AcquireControl(lease.ID, "alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := renewed.ExpiresAt.Sub(now); got != DefaultControlTTL {
		t.Fatalf("renewed control TTL = %s, want %s", got, DefaultControlTTL)
	}
}
