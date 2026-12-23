package group

import (
	"context"
	"errors"
	"testing"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestDestroyCheckpointFailuresStayFencedAndResumeInOrder(t *testing.T) {
	cases := []struct {
		name                          string
		fail                          func(Record) bool
		runtimeDeleted, volumeDeleted bool
		cleanerCalls                  int
	}{
		{"intent", func(r Record) bool { return r.State == Deleting }, false, false, 0},
		{"runtime", func(r Record) bool { return r.RuntimeDeleted }, true, false, 0},
		{"workspace", func(r Record) bool { return r.WorkspaceDeleted }, true, true, 0},
		{"data", func(r Record) bool { return r.DataDeleted }, true, true, 1},
		{"tombstone", func(r Record) bool { return r.State == Destroyed }, true, true, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.acquire(t, "alice")
			f.auth.dissolved = true
			f.repo.failSave = tc.fail
			if err := f.s.Purge(t.Context(), "group-a"); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			if f.p.runtimeExists == tc.runtimeDeleted || (f.p.volumeDeletes > 0) != tc.volumeDeleted || f.cleaner.calls != tc.cleanerCalls {
				t.Fatal("cleanup crossed failed checkpoint")
			}
			f.repo.failSave = nil
			if err := f.s.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			r := f.record(t)
			if r.State != Destroyed || !r.RuntimeDeleted || !r.WorkspaceDeleted || !r.DataDeleted || f.p.volumeDeletes != 1 {
				t.Fatalf("incomplete recovery: %+v", r)
			}
			if err := f.s.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDestroyExternalFailuresPreserveVolumeAndRecover(t *testing.T) {
	for _, stage := range []string{"retire", "runtime observation", "workspace claim", "volume deletion", "volume asynchronous"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			f.acquire(t, "alice")
			p := f.failures()
			f.auth.dissolved = true
			switch stage {
			case "retire":
				p.retireErr = errInjected
			case "runtime observation":
				p.get = func(context.Context, sandbox.Handle) (sandbox.Status, error) { return sandbox.Status{}, errInjected }
			case "workspace claim":
				p.ensure = func(context.Context, sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
					return sandbox.PersistentWorkspaceStatus{}, errInjected
				}
			case "volume deletion":
				p.volumeDelete = func(context.Context, string, string) error { return errInjected }
			case "volume asynchronous":
				p.volumeDelete = func(context.Context, string, string) error { return nil }
			}
			if err := f.s.Purge(t.Context(), "group-a"); err == nil {
				t.Fatal("uncertain deletion accepted")
			}
			if f.record(t).State != Deleting || f.p.volumeDeletes != 0 || f.cleaner.calls != 0 {
				t.Fatal("uncertain deletion removed protected data")
			}
			p.retireErr, p.get, p.ensure, p.volumeDelete = nil, nil, nil, nil
			if err := f.s.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.record(t).State != Destroyed || f.p.volumeDeletes != 1 || p.retireCalls == 0 || p.retireDeadline <= 0 || p.retireDeadline > time.Minute {
				t.Fatal("recovery or retirement deadline failed")
			}
		})
	}
}

func TestDestroyDiscoveryFiltersInstallationAndEnvironmentAndRetriesFailures(t *testing.T) {
	for _, stage := range []string{"list", "delete", "fence"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			f.p.createErr = errInjected
			if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			p := f.failures()
			real := f.p.handle
			p.list = func(context.Context) ([]sandbox.Handle, error) {
				if stage == "list" {
					return nil, errInjected
				}
				return []sandbox.Handle{{ID: "foreign-installation", TaskID: real.TaskID, InstallationID: "other"}, {ID: "foreign-group", TaskID: "other", InstallationID: real.InstallationID}, real}, nil
			}
			if stage == "delete" {
				f.p.deleteErr = errInjected
			}
			if stage == "fence" {
				f.s.cfg.Provider = &discoveryFencer{failureProvider: p, err: errInjected}
			}
			f.auth.dissolved = true
			if err := f.s.Purge(t.Context(), "group-a"); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			if f.p.volumeDeletes != 0 || f.cleaner.calls != 0 {
				t.Fatal("discovery failure removed volume")
			}
			p.list = nil
			f.p.deleteErr = nil
			f.s.cfg.Provider = p
			if err := f.s.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.record(t).State != Destroyed || f.p.runtimeExists {
				t.Fatal("discovery did not recover")
			}
		})
	}
}

type discoveryFencer struct {
	*failureProvider
	err error
}

func (p *discoveryFencer) FenceLifecycleOperation(context.Context, sandbox.Handle, string, string) error {
	return p.err
}

func TestDestroyRejectsChangedOrUnidentifiedVolumeAtBothCheckpoints(t *testing.T) {
	for _, stage := range []string{"claim error", "claim changed", "claim empty", "delete error", "delete changed", "delete empty", "confirmation error"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			f.acquire(t, "alice")
			p := f.failures()
			calls := 0
			p.volumeGet = func(context.Context, string) (sandbox.PersistentWorkspaceStatus, error) {
				calls++
				status := f.p.workspace
				trigger := calls == 1 && stage[:5] == "claim" || calls == 2 && stage[:6] == "delete" || calls == 3 && stage == "confirmation error"
				if trigger {
					switch stage {
					case "claim error", "delete error", "confirmation error":
						return status, errInjected
					case "claim changed", "delete changed":
						status.Identity = "replacement"
					case "claim empty", "delete empty":
						status.Identity = ""
					}
				}
				return status, nil
			}
			f.auth.dissolved = true
			if err := f.s.Purge(t.Context(), "group-a"); err == nil {
				t.Fatal("unsafe volume status accepted")
			}
			if f.cleaner.calls != 0 || f.record(t).WorkspaceDeleted {
				t.Fatal("advanced past unconfirmed volume deletion")
			}
			if stage != "confirmation error" && f.p.volumeDeletes != 0 {
				t.Fatal("deleted wrong or unconfirmed volume")
			}
			p.volumeGet = nil
			if err := f.s.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.record(t).State != Destroyed || f.p.volumeDeletes != 1 {
				t.Fatal("volume recovery failed")
			}
		})
	}
}

func TestDestroyRetirementNotFoundAndAlreadyDeletedVolumeAreIdempotent(t *testing.T) {
	f := newFixture(t)
	f.acquire(t, "alice")
	p := f.failures()
	p.retireErr = sandbox.ErrNotFound
	p.volumeDelete = func(ctx context.Context, ref, id string) error {
		if err := f.p.DeletePersistentWorkspace(ctx, ref, id); err != nil {
			return err
		}
		return sandbox.ErrNotFound
	}
	f.auth.dissolved = true
	if err := f.s.Purge(t.Context(), "group-a"); err != nil {
		t.Fatal(err)
	}
	if f.record(t).State != Destroyed || p.retireCalls != 1 || f.p.volumeDeletes != 1 {
		t.Fatal("not-found prevented convergence")
	}
}
