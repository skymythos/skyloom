package group

import (
	"context"
	"errors"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestProvisionRejectsUnusableVolumeBeforeRuntimeCreation(t *testing.T) {
	cases := []struct {
		name   string
		status sandbox.PersistentWorkspaceStatus
		err    error
	}{
		{name: "uncertain ensure", err: errInjected},
		{name: "missing reference", status: sandbox.PersistentWorkspaceStatus{Identity: "uid"}},
		{name: "missing identity", status: sandbox.PersistentWorkspaceStatus{Reference: "ref"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			p := f.failures()
			p.ensure = func(context.Context, sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
				return tc.status, tc.err
			}
			if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); err == nil {
				t.Fatal("accepted unusable volume")
			}
			r := f.record(t)
			if r.State != Provisioning || r.Workspace.Identity != "" || f.p.creates != 0 || f.auth.owner != "" {
				t.Fatalf("published partial allocation: %+v", r)
			}
			p.ensure = nil
			f.acquire(t, "bob")
			if f.p.creates != 1 || f.auth.owner != "bob" {
				t.Fatal("retry failed")
			}
		})
	}
}

func TestProvisionCheckpointsRecoverWithoutPublishingPartialAccess(t *testing.T) {
	cases := []struct {
		name string
		fail func(Record) bool
	}{
		{"initial record", func(r Record) bool { return r.Workspace.Identity == "" }},
		{"volume identity", func(r Record) bool { return r.Workspace.Identity != "" && r.Handle.ID == "" }},
		{"runtime ready", func(r Record) bool { return r.State == Running }},
		{"lease", func(r Record) bool { return len(r.Leases) > 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.repo.failSave = tc.fail
			a, err := f.s.Acquire(t.Context(), "group-a", "alice")
			if !errors.Is(err, errInjected) || a.LeaseID != "" {
				t.Fatalf("access=%+v err=%v", a, err)
			}
			f.repo.failSave = nil
			a, err = f.s.Ensure(t.Context(), "group-a", "bob")
			if err != nil || a.LeaseID == "" || f.p.creates != 1 || len(f.record(t).Leases) != 1 {
				t.Fatalf("recovery access=%+v err=%v", a, err)
			}
		})
	}
}

func TestProvisionClaimAndObservationFailuresRetainIdentity(t *testing.T) {
	for _, stage := range []string{"claim", "empty handle", "observe", "administrator"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			p := f.failures()
			switch stage {
			case "claim":
				p.ensure = func(ctx context.Context, w sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
					if w.Identity != "" {
						return sandbox.PersistentWorkspaceStatus{}, errInjected
					}
					return f.p.EnsurePersistentWorkspace(ctx, w)
				}
			case "empty handle":
				p.create = func(context.Context, sandbox.SandboxSpec) (sandbox.Handle, error) { return sandbox.Handle{}, nil }
			case "observe":
				p.get = func(context.Context, sandbox.Handle) (sandbox.Status, error) { return sandbox.Status{}, errInjected }
			case "administrator":
				f.auth.claimErr = errInjected
			}
			if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); err == nil {
				t.Fatal("failure was ignored")
			}
			before := f.record(t)
			if before.Workspace.Identity != "volume-uid" || len(before.Leases) != 0 || f.auth.owner != "" {
				t.Fatal("partial result escaped")
			}
			p.ensure, p.create, p.get = nil, nil, nil
			f.auth.claimErr = nil
			f.acquire(t, "bob")
			if f.record(t).EnvironmentID != before.EnvironmentID || f.p.creates != 1 {
				t.Fatal("retry changed resource identity")
			}
		})
	}
}

func TestAcquireFinishesInterruptedStopAndHonorsStartingCheckpoint(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	if err := f.s.Release(t.Context(), "group-a", a.LeaseID); err != nil {
		t.Fatal(err)
	}
	f.p.stopErr = errInjected
	if err := f.s.Stop(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if _, err := f.s.Acquire(t.Context(), "group-a", "bob"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	f.p.stopErr = nil
	f.repo.failSave = func(r Record) bool { return r.State == Starting }
	if _, err := f.s.Acquire(t.Context(), "group-a", "bob"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if f.record(t).State != Sleeping || f.p.starts != 0 {
		t.Fatal("started without durable starting checkpoint")
	}
	f.repo.failSave = nil
	f.acquire(t, "bob")
	if f.record(t).State != Running || f.p.creates != 1 {
		t.Fatal("interrupted stop failed to recover")
	}
}

func TestAcquireRefusesUnavailableOriginalVolume(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "not ready", true: "missing"}[missing], func(t *testing.T) {
			f := newFixture(t)
			f.acquire(t, "alice")
			if missing {
				f.p.workspace = sandbox.PersistentWorkspaceStatus{}
			} else {
				f.p.workspace.Ready = false
			}
			if _, err := f.s.Acquire(t.Context(), "group-a", "bob"); err == nil {
				t.Fatal("unavailable volume accepted")
			}
			if f.p.starts != 0 || f.p.creates != 1 || len(f.record(t).Leases) != 1 {
				t.Fatal("unavailable volume caused mutation")
			}
		})
	}
}

func TestGetReportsPartialAllocationAndPropagatesObservationFailure(t *testing.T) {
	f := newFixture(t)
	f.p.createErr = errInjected
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	a, err := f.s.Get(t.Context(), "group-a", "bob")
	if err != nil || a.State != Provisioning || a.Handle.ID != "" || a.RuntimeEndpoint != "" {
		t.Fatalf("partial=%+v err=%v", a, err)
	}
	f.p.createErr = nil
	f.acquire(t, "alice")
	p := f.failures()
	p.get = func(context.Context, sandbox.Handle) (sandbox.Status, error) { return sandbox.Status{}, errInjected }
	if _, err = f.s.Get(t.Context(), "group-a", "bob"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if len(f.record(t).Leases) != 1 || f.p.starts != 0 {
		t.Fatal("Get mutated lifecycle")
	}
	p.get = nil
	a, err = f.s.Get(t.Context(), "group-a", "bob")
	if err != nil || a.OwnerID != "group-a" || a.RuntimeEndpoint == "" {
		t.Fatalf("get=%+v err=%v", a, err)
	}
}

func TestFencedGroupRejectsReadRenewStopAndTransfer(t *testing.T) {
	f := newFixture(t)
	a := f.acquire(t, "alice")
	f.auth.dissolved = true
	f.p.deleteErr = errInjected
	if err := f.s.Purge(t.Context(), "group-a"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	f.auth.dissolved = false
	_, getErr := f.s.Get(t.Context(), "group-a", "alice")
	_, renewErr := f.s.Renew(t.Context(), "group-a", "alice", a.LeaseID)
	for _, err := range []error{getErr, renewErr, f.s.Stop(t.Context(), "group-a", "alice"), f.s.TransferAdministrator(t.Context(), "group-a", "alice", "bob")} {
		if !errors.Is(err, ErrFenced) {
			t.Fatalf("fence bypass: %v", err)
		}
	}
	if f.auth.owner != "alice" || f.p.starts != 0 || f.p.stops != 0 {
		t.Fatal("fenced group mutated")
	}
}
