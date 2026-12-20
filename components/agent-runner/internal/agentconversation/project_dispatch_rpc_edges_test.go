package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestRunnerDispatchRPCRejectsMalformedAndForeignScope(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	server := &Server{store: f.store, generation: 7}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	requests := []api.Request{
		{Operation: api.DispatchGet, WorkspaceID: f.authority.WorkspaceID, Value: json.RawMessage(`{`)},
		{Operation: api.DispatchGet, WorkspaceID: "other", Value: encode(api.ProjectDispatchCommand{Authority: f.authority, WorkItemID: "work"})},
		{Operation: api.DispatchPrepared, WorkspaceID: f.authority.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: f.authority})},
		{Operation: api.DispatchDecide, WorkspaceID: f.authority.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: f.authority})},
	}
	for _, request := range requests {
		reply, err := server.Call(ctx, &request)
		if err != nil || reply.Error != "invalid" {
			t.Fatalf("invalid RPC accepted: %+v %+v %v", request, reply, err)
		}
	}
	wrong := f.authority
	wrong.Epoch++
	reply, err := server.Call(ctx, &api.Request{Operation: api.DispatchList, WorkspaceID: wrong.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: wrong})})
	if err != nil || reply.Error != "forbidden" {
		t.Fatalf("foreign epoch: %+v %v", reply, err)
	}
	foreign := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "other", "x-fusion-runtime-generation", "7"))
	_, err = server.Call(foreign, &api.Request{Operation: api.DispatchList, WorkspaceID: f.authority.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: f.authority})})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("other owner: %v", err)
	}
}

func TestRunnerDispatchUnknownPreparationCannotConsumeClaim(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "bad-preparation")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	executor := &dispatchTestExecutor{started: make(chan native.RunRequest, 1)}
	server := &Server{store: f.store, generation: 7, executor: executor}
	local, err := f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = f.store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	prepared := claimPreparationRPC(t, server, f)
	bad := api.ProjectDispatchPrepared{Claim: prepared.Claim, Disposition: "unknown"}
	reply, err := callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &bad})
	if err != nil || reply.Error != "invalid" {
		t.Fatalf("unknown disposition: %+v %v", reply, err)
	}
	altered := prepared.Claim
	altered.AuthorityEpoch++
	reply, err = callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: altered, Disposition: "allow"}})
	if err != nil || reply.Error != "conflict" {
		t.Fatalf("wrong epoch: %+v %v", reply, err)
	}
	value, err := f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "bad-preparation", OperationRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	saved := value.(api.ProjectDispatchRecord)
	if saved.Fence != prepared.Claim.Fence || !saved.LeaseUntil.Equal(prepared.Record.LeaseUntil) || saved.Operation.Revision != prepared.Record.Operation.Revision {
		t.Fatalf("failed completion changed claim: %+v", saved)
	}
	reply, err = callPreparationRPC(t, server, f, api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: prepared.Claim, Disposition: "allow"}})
	if err != nil || reply.Error != "" {
		t.Fatalf("valid claim after invalid: %+v %v", reply, err)
	}
}

func TestRunnerDispatchExpiredThreadAuthorizationRequiresFreshPreparation(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "expired-authorization")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := dispatchRecord(t.Context(), tx, f.authority, record.Operation.WorkItemID, 1)
	if err != nil {
		t.Fatal(err)
	}
	saved.AuthorizedUntil = time.Now().Add(-time.Second)
	if err = saveProjectDispatch(t.Context(), tx, saved); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7, executor: &dispatchTestExecutor{started: make(chan native.RunRequest, 1)}}
	local, err := f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.stepLocalDispatch(t.Context(), &local); err != nil {
		t.Fatal(err)
	}
	if err = f.store.saveLocalDispatch(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.Thread(t.Context(), f.authority.WorkspaceID, record.Operation.ThreadID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired authorization created thread: %v", err)
	}
	fresh := claimPreparationRPC(t, server, f)
	if fresh.Kind != "thread" || fresh.Record.Operation.ID != record.Operation.ID {
		t.Fatalf("fresh preparation: %+v", fresh)
	}
}

func TestRunnerDispatchExistingThreadBindingCannotBeOverwritten(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	project, err := f.store.project(t.Context(), f.store.db, f.authority.WorkspaceID, f.authority.ProjectID, true)
	if err != nil {
		t.Fatal(err)
	}
	thread := bindThreadFixture(t, f.store, createThreadFixture(t, f.store, threadCreateRequest(project, f.parent, "existing-bound")), 1)
	record := f.record(t, "different-work")
	record.Input.ExistingThreadID = thread.ID
	record.Operation.ExistingThreadID = thread.ID
	record.Operation.ThreadID = thread.ID
	record.InputSHA256 = projectdispatch.InputDigest(record.Input)
	if _, err = f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := dispatchRecord(t.Context(), tx, f.authority, record.Operation.WorkItemID, 1)
	if err != nil {
		t.Fatal(err)
	}
	saved.AuthorizedUntil = time.Now().Add(time.Minute)
	if err = saveProjectDispatch(t.Context(), tx, saved); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	local, err := f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7}
	if _, err = server.prepareLocalDispatchThread(t.Context(), local); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign work bound: %v", err)
	}
	after, err := f.store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.WorkItemID != thread.WorkItemID || after.OperationRevision != thread.OperationRevision || after.ExecutionGeneration != thread.ExecutionGeneration {
		t.Fatalf("existing binding overwritten: before=%+v after=%+v", thread, after)
	}
}

func TestRunnerDispatchRecoversFailedThreadPreparationWithoutDuplicate(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "prepare-thread-recovery")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	workspace := &threadWorkspaceStub{prepare: func(context.Context, api.Thread) (api.Thread, error) {
		return api.Thread{}, errors.New("checkout unavailable")
	}}
	f.store.SetThreadWorkspace(workspace)
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := dispatchRecord(t.Context(), tx, f.authority, record.Operation.WorkItemID, 1)
	if err != nil {
		t.Fatal(err)
	}
	saved.AuthorizedUntil = time.Now().Add(time.Minute)
	if err = saveProjectDispatch(t.Context(), tx, saved); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	local, err := f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7}
	if _, err = server.prepareLocalDispatchThread(t.Context(), local); err == nil {
		t.Fatal("failed checkout reported success")
	}
	failed, err := f.store.Thread(t.Context(), f.authority.WorkspaceID, record.Operation.ThreadID)
	if err != nil || failed.State != api.ThreadFailed {
		t.Fatalf("failed thread: %+v %v", failed, err)
	}
	workspace.prepare = nil
	recovered, err := server.prepareLocalDispatchThread(t.Context(), local)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.ID != failed.ID || recovered.State != api.ThreadActive || recovered.WorkItemID != record.Operation.WorkItemID || recovered.ExecutionGeneration != 1 {
		t.Fatalf("invalid recovered thread: %+v", recovered)
	}
	var count int
	if err = f.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM project_threads WHERE project=? AND id=?`, f.authority.ProjectID, record.Operation.ThreadID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate thread count=%d %v", count, err)
	}
}
