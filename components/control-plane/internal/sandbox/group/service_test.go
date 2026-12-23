package group

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAcquireUsesGroupIdentityAndNativeRuntime(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	b := f.acquire(t, "bob")
	if a.OwnerID != "group-a" || a.EnvironmentID != b.EnvironmentID || a.LeaseID == b.LeaseID || f.p.creates != 1 {
		t.Fatalf("access=%+v second=%+v creates=%d", a, b, f.p.creates)
	}
	if a.RuntimeEndpoint != "http://10.0.0.8:8081" || a.Generation != 1 || a.RunnerAccess.Endpoint == "" {
		t.Fatalf("missing workspace access: %+v", a)
	}
	spec := f.p.spec
	if spec.OwnerID != "group-a" || spec.WorkspaceID != "" || spec.PersistentWorkspace.BootstrapOwnerID != "group-a" {
		t.Fatalf("wrong resource identity: %+v", spec)
	}
	if strings.Join(spec.Bootstrap.Runtime.Command, " ") != "/app/fusion-harness sandbox" {
		t.Fatal(spec.Bootstrap.Runtime.Command)
	}
	for _, env := range spec.Bootstrap.Runtime.Env {
		if strings.Contains(env.Name, "MODEL") || strings.Contains(env.Name, "DEVELOPMENT_USER") || strings.Contains(env.Value, "alice") {
			t.Fatalf("personal configuration leaked: %+v", env)
		}
	}
	if f.auth.owner != "alice" {
		t.Fatal(f.auth.owner)
	}
	if err := f.s.TransferAdministrator(t.Context(), "group-a", "alice", "outsider"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	if err := f.s.TransferAdministrator(t.Context(), "group-a", "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	if f.auth.owner != "bob" || f.record(t).Spec.OwnerID != "group-a" {
		t.Fatal("administrator transfer changed resource owner")
	}
}

func TestConcurrentFirstUseCreatesOneEnvironmentAndClaimsOneAdministrator(t *testing.T) {
	f := newFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.p.createEntered, f.p.createRelease = entered, release
	results := make(chan error, 2)
	go func() { _, err := f.s.Acquire(t.Context(), "group-a", "alice"); results <- err }()
	<-entered
	go func() { _, err := f.s.Acquire(t.Context(), "group-a", "bob"); results <- err }()
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if f.p.creates != 1 || f.auth.owner != "alice" || len(f.record(t).Leases) != 2 {
		t.Fatalf("creates=%d owner=%s", f.p.creates, f.auth.owner)
	}
}

func TestFailedOrUnverifiedUseCannotClaimAdministrator(t *testing.T) {
	f := newFixture(t)
	if _, err := f.s.Acquire(t.Context(), "group-a", "outsider"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	if f.p.creates != 0 {
		t.Fatal("unauthorized create")
	}
	f.p.ready = false
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	if f.auth.owner != "" || len(f.record(t).Leases) != 0 {
		t.Fatal("not-ready call claimed administrator")
	}
	f.auth.members["alice"] = false
	f.p.ready = true
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	if f.auth.owner != "" {
		t.Fatal("removed member became administrator")
	}
	f.acquire(t, "bob")
	if f.auth.owner != "bob" {
		t.Fatal(f.auth.owner)
	}
}

func TestIdleSleepHonorsLeasesAndActualExecutionThenRetainsVolume(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	f.now = f.now.Add(90 * time.Second)
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.p.stops != 0 {
		t.Fatal("live lease was stopped")
	}
	f.now = f.now.Add(40 * time.Second)
	f.activity.active = true
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.p.stops != 0 {
		t.Fatal("active execution was stopped after lease expiration")
	}
	f.activity.active = false
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Sleeping || f.p.workspace.Identity != "volume-uid" || f.p.volumeDeletes != 0 {
		t.Fatal("sleep removed durable workspace")
	}
	b := f.acquire(t, "bob")
	if b.EnvironmentID != a.EnvironmentID || f.p.creates != 1 || f.p.starts == 0 {
		t.Fatal("resume replaced environment")
	}
}

func TestLeaseRenewalOwnershipExpirationAndRelease(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	if err := f.s.Stop(t.Context(), "group-a", "alice"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if _, err := f.s.Renew(t.Context(), "group-a", "bob", a.LeaseID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	renewed, err := f.s.Renew(t.Context(), "group-a", "alice", a.LeaseID)
	if err != nil || !renewed.LeaseExpiresAt.After(a.LeaseExpiresAt) {
		t.Fatalf("renew=%+v err=%v", renewed, err)
	}
	f.auth.members["alice"] = false
	if _, err = f.s.Renew(t.Context(), "group-a", "alice", a.LeaseID); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	for range 2 {
		if err = f.s.Release(t.Context(), "group-a", a.LeaseID); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.record(t).Leases) != 0 {
		t.Fatal("release retained lease")
	}
	f.now = f.now.Add(3 * time.Minute)
	if _, err = f.s.Renew(t.Context(), "group-a", "bob", a.LeaseID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestPermissionLossAndActivityLookupFailureNeverDestroy(t *testing.T) {
	f := newFixture(t)
	f.acquire(t, "alice")
	f.auth.members["alice"] = false
	if _, err := f.s.Get(t.Context(), "group-a", "alice"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	if err := f.s.DestroyDissolved(t.Context(), "group-a"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	f.now = f.now.Add(5 * time.Minute)
	f.activity.err = errInjected
	if err := f.s.Reconcile(t.Context()); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if f.p.stops != 0 || f.p.deletes != 0 || f.p.volumeDeletes != 0 || f.cleaner.calls != 0 {
		t.Fatal("permission or lookup failure destroyed resources")
	}
}
