package group

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestUncertainCreationReplaysFrozenSpecAfterRestart(t *testing.T) {
	f := newFixture(t)
	f.p.createErr = errInjected
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if f.record(t).Handle.ID != "" || f.auth.owner != "" {
		t.Fatal("uncertain create was published")
	}
	original := f.p.spec
	cfg := f.s.cfg
	cfg.Runtime.Image = "registry.example/new@sha256:" + strings.Repeat("c", 64)
	var err error
	f.s, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.p.createErr = nil
	f.acquire(t, "bob")
	before, _ := original.SpecDigest()
	after, _ := f.p.spec.SpecDigest()
	if before != after || f.p.creates != 1 || f.auth.owner != "bob" {
		t.Fatal("restart changed frozen creation input or claimed wrong owner")
	}
}

func TestCreationHandleCheckpointFailureRecoversWithoutDuplicateRuntime(t *testing.T) {
	f := newFixture(t)
	f.repo.failSave = func(r Record) bool { return r.Handle.ID != "" }
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	f.repo.failSave = nil
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Running || f.p.creates != 1 || f.auth.owner != "" {
		t.Fatal("recovery duplicated runtime or assigned owner without user")
	}
	f.acquire(t, "bob")
}

func TestStopAndStartRecoverAfterUncertainProviderResults(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	if err := f.s.Release(t.Context(), "group-a", a.LeaseID); err != nil {
		t.Fatal(err)
	}
	f.p.stopErr = errInjected
	if err := f.s.Stop(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if f.record(t).State != Stopping {
		t.Fatal(f.record(t).State)
	}
	f.p.stopErr = nil
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Sleeping {
		t.Fatal(f.record(t).State)
	}
	f.p.startErr = errInjected
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if f.record(t).State != Starting {
		t.Fatal(f.record(t).State)
	}
	f.p.startErr = nil
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Running || f.p.workspace.Identity != "volume-uid" {
		t.Fatal("start recovery failed")
	}
}

func TestResumeRefusesReplacementVolume(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	if err := f.s.Release(t.Context(), "group-a", a.LeaseID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Stop(t.Context(), "group-a", "alice"); err != nil {
		t.Fatal(err)
	}
	f.p.workspace.Identity = "replacement-volume"
	if _, err := f.s.Acquire(t.Context(), "group-a", "bob"); err == nil {
		t.Fatal("replacement volume accepted")
	}
	if f.p.starts != 0 {
		t.Fatal("started runtime against replacement volume")
	}
}

func TestDissolutionFencesBeforeFailureAndResumesCleanup(t *testing.T) {
	f := newFixture(t)
	f.acquire(t, "alice")
	f.auth.dissolved = true
	f.p.deleteErr = errInjected
	if err := f.s.DestroyDissolved(t.Context(), "group-a"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	r := f.record(t)
	if r.State != Deleting || len(r.Leases) != 0 || f.p.volumeDeletes != 0 {
		t.Fatal("cleanup ran before durable fence")
	}
	f.auth.dissolved = false // 即使授权来源瞬时回退，本地 fence 也不能重新开放。
	if _, err := f.s.Acquire(t.Context(), "group-a", "bob"); !errors.Is(err, ErrFenced) {
		t.Fatal(err)
	}
	f.p.deleteErr = nil
	f.cleaner.err = errInjected
	if err := f.s.Reconcile(t.Context()); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	r = f.record(t)
	if !r.RuntimeDeleted || !r.WorkspaceDeleted || r.DataDeleted || f.p.volumeDeletes != 1 {
		t.Fatalf("partial cleanup=%+v", r)
	}
	f.cleaner.err = nil
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Destroyed || f.p.volumeDeletes != 1 || f.cleaner.calls != 2 {
		t.Fatal("cleanup did not converge idempotently")
	}
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, ErrFenced) {
		t.Fatal(err)
	}
}

func TestAsyncRuntimeDeletionCannotDeleteMountedVolume(t *testing.T) {
	f := newFixture(t)
	f.acquire(t, "alice")
	f.auth.dissolved = true
	f.p.asyncDelete = true
	if err := f.s.Purge(t.Context(), "group-a"); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	if f.p.volumeDeletes != 0 || f.cleaner.calls != 0 {
		t.Fatal("deleted mounted volume or data")
	}
	f.p.runtimeExists = false
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Destroyed {
		t.Fatal(f.record(t).State)
	}
}

func TestDissolutionCleansUncertainCreateByDiscoveryAndMissingGroup(t *testing.T) {
	f := newFixture(t)
	f.p.createErr = errInjected
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	f.auth.dissolved = true
	if err := f.s.Purge(t.Context(), "group-a"); err != nil {
		t.Fatal(err)
	}
	if f.p.runtimeExists || f.p.volumeDeletes != 1 || f.cleaner.calls != 1 {
		t.Fatal("uncertain create leaked runtime or volume")
	}
	for range 2 {
		if err := f.s.Purge(t.Context(), "never-used-group"); err != nil {
			t.Fatal(err)
		}
	}
	if f.cleaner.calls != 2 {
		t.Fatal("empty group cleanup is not idempotent")
	}
}

func TestReconcileDiscoversConfirmedDissolutionBeforeIdleOrProvisioning(t *testing.T) {
	f := newFixture(t)
	f.acquire(t, "alice")
	f.auth.dissolved = true
	f.now = f.now.Add(time.Second)
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Destroyed || f.p.stops != 0 {
		t.Fatal("confirmed dissolution followed idle path")
	}
}
