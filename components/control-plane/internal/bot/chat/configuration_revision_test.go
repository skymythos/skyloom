package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type revisionModels struct {
	workerModelResolver
	lock workspaceagent.ModelLock
	err  error
}

func (m *revisionModels) LockModel(context.Context, workspaceagent.ModelRef, string) (workspaceagent.ModelLock, error) {
	return m.lock, m.err
}

func TestNativeConfigurationRevisionTracksFrozenInputsAndAuthorization(t *testing.T) {
	models := &revisionModels{lock: testModelLock}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Models: models})
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}
	q := workspaceagent.NativeConfigurationRequest{WorkspaceID: "w", RuntimeID: "pi", ModelRef: workspaceagent.ModelRef{GatewayID: "g", Model: "m"}}
	before, err := a.NativeConfigurationRevision(t.Context(), p, q)
	if err != nil || before == "" {
		t.Fatal(before, err)
	}
	for _, change := range []func(){func() { models.lock.GatewayRevision++ }, func() { models.lock.CredentialRevision++ }, func() { models.lock.ContextWindowTokens++ }} {
		change()
		after, err := a.NativeConfigurationRevision(t.Context(), p, q)
		if err != nil || after == before {
			t.Fatal("stale revision", err)
		}
		before = after
	}
	if _, err := a.NativeConfigurationRevision(t.Context(), iam.Principal{SubjectID: "other"}, q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal(err)
	}
	a.ValidateRuntimeTarget = func(context.Context, iam.Principal, string, string, string) error { return workspaceagent.ErrConflict }
	if _, err := a.NativeConfigurationRevision(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("target not reauthorized", err)
	}
	a.ValidateRuntimeTarget = nil
	models.err = workspaceagent.ErrCapabilityUnavailable
	if _, err := a.NativeConfigurationRevision(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal(err)
	}
	(*a.ModelsPtrForTest()) = nil
	if _, err := a.NativeConfigurationRevision(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal(err)
	}
}

func TestNativeConfigurationRevisionSeparatesMachineGeneration(t *testing.T) {
	a := &workspaceagent.Application{}
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}
	q := workspaceagent.NativeConfigurationRequest{WorkspaceID: "w", RuntimeID: "pi"}
	ctx := executionenvironment.WithMachine(t.Context(), "machine-a")
	before, err := a.NativeConfigurationRevision(ctx, p, q)
	if err != nil {
		t.Fatal(err)
	}
	ctx = executionenvironment.WithRuntimeConstraint(ctx, executionenvironment.RuntimeConstraint{MachineID: "machine-a", Generation: 2})
	after, err := a.NativeConfigurationRevision(ctx, p, q)
	if err != nil || before == after {
		t.Fatal("machine generation shared", err)
	}
}
