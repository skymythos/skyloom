package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type dispatchRouteRepository struct {
	*threadToolRepository
	call func(api.Request) (json.RawMessage, error)
}

func (r dispatchRouteRepository) CallProject(ctx context.Context, owner string, request api.Request) (json.RawMessage, error) {
	switch request.Operation {
	case api.DispatchGet, api.DispatchList, api.DispatchCreate, api.DispatchDecide, api.DispatchCancel:
		return r.call(request)
	default:
		return r.threadToolRepository.CallProject(ctx, owner, request)
	}
}

func newDispatchRouteFixture(t *testing.T) (*threadToolFixture, *chattest.MemoryProjectDispatchRepository, api.ProjectDispatchRecord) {
	t.Helper()
	f, repo, q := newDispatchFixture(t)
	q, err := workspaceagent.NormalizeDispatch(q)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := repo.ClaimRunnerDispatchAuthority(t.Context(), workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID))
	if err != nil || owner == nil {
		t.Fatalf("owner: %+v %v", owner, err)
	}
	var input api.ProjectDispatchRequest
	if err = workspaceagent.ConvertLocal(q, &input); err != nil {
		t.Fatal(err)
	}
	record := api.ProjectDispatchRecord{Authority: *owner, Input: input, InputSHA256: workspaceagent.DispatchDigest(q), Commands: map[string]string{}, Operation: api.ProjectDispatchOperation{ProjectDispatchRequest: input, ID: workspaceagent.DispatchID(f.principal, q), OrganizationID: owner.OrganizationID, UserID: owner.UserID, Revision: 3, RequestSHA256: "frozen", Phase: "awaiting_approval"}}
	return f, repo, record
}

func TestRunnerDispatchRegistrationRoutePreservesOneIdentityAcrossFailures(t *testing.T) {
	for _, mode := range []string{"existing", "changed-input", "unavailable", "bad-create-json", "foreign-create-scope", "create"} {
		t.Run(mode, func(t *testing.T) {
			f, repo, record := newDispatchRouteFixture(t)
			var q workspaceagent.ProjectThreadDispatchRequest
			if err := workspaceagent.ConvertLocal(record.Input, &q); err != nil {
				t.Fatal(err)
			}
			created := 0
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = dispatchRouteRepository{threadToolRepository: f.repo, call: func(request api.Request) (json.RawMessage, error) {
				switch request.Operation {
				case api.DispatchGet:
					if mode == "unavailable" {
						return nil, workspaceagent.ErrAgentServerUnavailable
					}
					if mode == "existing" || mode == "changed-input" {
						return workspaceagent.DispatchPayloadForTest(record), nil
					}
					return nil, workspaceagent.ErrNotFound
				case api.DispatchList:
					return json.RawMessage(`[]`), nil
				case api.DispatchCreate:
					created++
					if mode == "bad-create-json" {
						return json.RawMessage(`{`), nil
					}
					var command api.ProjectDispatchCommand
					if err := json.Unmarshal(request.Value, &command); err != nil || command.Record == nil {
						t.Fatalf("create request: %v", err)
					}
					if mode == "foreign-create-scope" {
						command.Record.Authority.Epoch++
					}
					return workspaceagent.DispatchPayloadForTest(command.Record), nil
				default:
					return nil, workspaceagent.ErrInvalid
				}
			}}
			if mode == "changed-input" {
				q.Objective = "different"
			}
			got, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			want := error(nil)
			switch mode {
			case "changed-input":
				want = workspaceagent.ErrIdempotencyConflict
			case "unavailable", "bad-create-json":
				want = workspaceagent.ErrAgentServerUnavailable
			case "foreign-create-scope":
				want = workspaceagent.ErrForbidden
			}
			if !errors.Is(err, want) {
				t.Fatalf("registration failure contract: %v, want %v", err, want)
			}
			if want == nil && got.ID != record.Operation.ID {
				t.Fatalf("request acquired another business identity: %+v", got)
			}
			if (mode == "existing" || mode == "changed-input" || mode == "unavailable") && created != 0 {
				t.Fatal("replay or failed lookup created another intent")
			}
			if len(repo.Records) != 0 {
				t.Fatal("registration failure fell back to the legacy ledger")
			}
		})
	}
}

func TestRunnerDispatchReadsFailClosedWithoutLegacyFallback(t *testing.T) {
	for _, mode := range []string{"unavailable", "bad-json", "foreign-scope", "foreign-work", "invalid-target"} {
		t.Run(mode, func(t *testing.T) {
			f, repo, record := newDispatchRouteFixture(t)
			broken := record
			want := workspaceagent.ErrAgentServerUnavailable
			switch mode {
			case "foreign-scope":
				broken.Authority.ProjectID = "foreign"
				want = workspaceagent.ErrForbidden
			case "foreign-work":
				broken.Operation.WorkItemID = "foreign"
				want = workspaceagent.ErrForbidden
			case "invalid-target":
				broken.Target = json.RawMessage(`"not a runtime constraint"`)
				want = workspaceagent.ErrInvalid
			}
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = dispatchRouteRepository{threadToolRepository: f.repo, call: func(request api.Request) (json.RawMessage, error) {
				if mode == "unavailable" {
					return nil, workspaceagent.ErrAgentServerUnavailable
				}
				if mode == "bad-json" {
					return json.RawMessage(`{`), nil
				}
				if request.Operation == api.DispatchList {
					return workspaceagent.DispatchPayloadForTest([]api.ProjectDispatchRecord{broken}), nil
				}
				return workspaceagent.DispatchPayloadForTest(broken), nil
			}}
			o := record.Operation
			if mode != "invalid-target" {
				if _, err := f.app.GetProjectThreadDispatch(t.Context(), f.principal, o.WorkspaceID, o.ProjectID, o.ParentConversationID, o.WorkItemID, o.OperationRevision); !errors.Is(err, want) {
					t.Fatalf("invalid Runner response became a public operation: %v", err)
				}
			}
			if mode != "foreign-work" {
				if _, err := f.app.ListProjectThreadDispatches(t.Context(), f.principal, o.WorkspaceID, o.ProjectID, o.ParentConversationID); !errors.Is(err, want) {
					t.Fatalf("invalid Runner response became a public ledger: %v", err)
				}
			}
			if len(repo.Records) != 0 {
				t.Fatal("read failure selected the legacy ledger")
			}
		})
	}
}

func TestRunnerDispatchDecisionFailureCannotGrantExecution(t *testing.T) {
	for _, mode := range []string{"unavailable", "bad-json", "foreign-scope", "stale-cas", "wrong-phase", "invalid-decision"} {
		t.Run(mode, func(t *testing.T) {
			f, repo, record := newDispatchRouteFixture(t)
			if mode == "wrong-phase" {
				record.Operation.Phase = "pending_capacity"
			}
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = dispatchRouteRepository{threadToolRepository: f.repo, call: func(request api.Request) (json.RawMessage, error) {
				if request.Operation == api.DispatchGet {
					return workspaceagent.DispatchPayloadForTest(record), nil
				}
				switch mode {
				case "unavailable":
					return nil, workspaceagent.ErrAgentServerUnavailable
				case "bad-json":
					return json.RawMessage(`{`), nil
				default:
					bad := record
					bad.Authority.Epoch++
					return workspaceagent.DispatchPayloadForTest(bad), nil
				}
			}}
			o := record.Operation
			q := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID, WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, ExpectedRevision: o.Revision, RequestSHA256: o.RequestSHA256, Decision: "approve", RequestID: mode}
			if mode == "stale-cas" {
				q.ExpectedRevision--
			}
			if mode == "invalid-decision" {
				q.Decision = "execute"
			}
			want := workspaceagent.ErrAgentServerUnavailable
			switch mode {
			case "stale-cas", "wrong-phase":
				want = workspaceagent.ErrConflict
			case "invalid-decision":
				want = workspaceagent.ErrInvalid
			case "foreign-scope":
				want = workspaceagent.ErrForbidden
			}
			if _, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, q); !errors.Is(err, want) {
				t.Fatalf("failed Runner decision reported unexpected result: %v", err)
			}
			if approved, err := repo.RunnerDispatchApproved(t.Context(), record.Authority, o); err != nil || approved {
				t.Fatalf("failed decision granted execution: %v %v", approved, err)
			}
			if len(repo.Records) != 0 {
				t.Fatal("failed decision mutated the legacy ledger")
			}
		})
	}
}

func TestRunnerDispatchLostDecisionReplyRecoversOnlyCommittedCommand(t *testing.T) {
	f, repo, record := newDispatchRouteFixture(t)
	o := record.Operation
	q := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID, WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, ExpectedRevision: o.Revision, RequestSHA256: o.RequestSHA256, Decision: "approve", RequestID: "lost-reply"}
	var decision api.ProjectDispatchDecision
	if err := workspaceagent.ConvertLocal(q, &decision); err != nil {
		t.Fatal(err)
	}
	key, digest := workspaceagent.RunnerDecisionKeyForTest(decision)
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = dispatchRouteRepository{threadToolRepository: f.repo, call: func(request api.Request) (json.RawMessage, error) {
		if request.Operation == api.DispatchGet {
			return workspaceagent.DispatchPayloadForTest(record), nil
		}
		record.Commands[key] = digest
		return nil, workspaceagent.ErrAgentServerUnavailable
	}}
	if _, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("lost response: %v", err)
	}
	if approved, _ := repo.RunnerDispatchApproved(t.Context(), record.Authority, o); approved {
		t.Fatal("lost response prematurely applied decision")
	}
	if approved, err := f.app.RunnerDispatchApproved(t.Context(), f.principal, record); err != nil || !approved {
		t.Fatalf("durably committed command did not recover: %v %v", approved, err)
	}
}

func TestRunnerDispatchRegistrationRejectsUntrustedOrRevokedInput(t *testing.T) {
	for _, mode := range []string{"bad-json", "invalid-work", "stale-authority", "missing-source", "archived", "root-denied"} {
		t.Run(mode, func(t *testing.T) {
			f, repo, record := newDispatchRouteFixture(t)
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = registrationProjectRepository{f.repo}
			q := record.Input
			source := f.turn.ID
			owner := record.Authority
			want := workspaceagent.ErrInvalid
			switch mode {
			case "invalid-work":
				q.WorkItemID = ""
			case "stale-authority":
				owner.Epoch++
				want = workspaceagent.ErrForbidden
			case "missing-source":
				source = "missing-turn"
				want = workspaceagent.ErrNotFound
			case "archived":
				f.repo.project.Archived = true
				want = workspaceagent.ErrConflict
			case "root-denied":
				f.app.DispatchRootAdmission = func(context.Context, iam.Principal, workspaceagent.Turn, string) error {
					return workspaceagent.ErrForbidden
				}
				want = workspaceagent.ErrForbidden
			}
			input := workspaceagent.DispatchPayloadForTest(q)
			if mode == "bad-json" {
				input = json.RawMessage(`{`)
			}
			if _, err := f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, owner, source, input); !errors.Is(err, want) {
				t.Fatalf("invalid registration was not rejected: %v, want %v", err, want)
			}
			if len(repo.Records) != 0 || len(repo.RunnerRegistrations) != 0 {
				t.Fatal("rejected registration created a dispatch or authorization receipt")
			}
		})
	}
}

func TestRunnerDispatchCancelRetainsRunnerAuthorityAndDecisionReceipt(t *testing.T) {
	f, repo, record := newDispatchRouteFixture(t)
	record.Operation.Phase = "accepted"
	o := record.Operation
	q := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID, WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, ExpectedRevision: o.Revision, RequestSHA256: o.RequestSHA256, RequestID: "stop-user-command"}
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = dispatchRouteRepository{threadToolRepository: f.repo, call: func(request api.Request) (json.RawMessage, error) {
		if request.Operation == api.DispatchGet {
			return workspaceagent.DispatchPayloadForTest(record), nil
		}
		if request.Operation != api.DispatchCancel {
			t.Fatalf("cancel used another execution operation: %s", request.Operation)
		}
		var command api.ProjectDispatchCommand
		if err := json.Unmarshal(request.Value, &command); err != nil || command.Decision == nil || command.Decision.Decision != "cancel" {
			t.Fatalf("cancel envelope: %+v %v", command, err)
		}
		record.Operation.Phase, record.Operation.CancelRequested = "cancel_requested", true
		return workspaceagent.DispatchPayloadForTest(record), nil
	}}
	got, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, q)
	if err != nil || !got.CancelRequested || got.Phase != "cancel_requested" {
		t.Fatalf("cancel treated accepted execution as already stopped: %+v %v", got, err)
	}
	// 用户重试同一取消命令时，Runner 展示版本已经推进也不能新增命令或被旧 CAS 拦截。
	record.Operation.Revision++
	replayed, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, q)
	if err != nil || replayed.ID != got.ID || !replayed.CancelRequested || len(repo.RunnerDecisions[workspaceagent.RunnerAuthorityKeyForTest(record.Authority)]) != 1 {
		t.Fatalf("same cancellation command was not idempotent: %+v %v", replayed, err)
	}
	if pending, err := repo.PendingRunnerDispatchDecisions(t.Context(), record.Authority, o.ID); err != nil || len(pending) != 0 {
		t.Fatalf("successful cancellation not applied: %+v %v", pending, err)
	}
	if len(repo.Records) != 0 {
		t.Fatal("Runner cancellation created legacy execution state")
	}
}
