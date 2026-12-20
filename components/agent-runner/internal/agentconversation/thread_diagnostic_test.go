package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadDiagnosticRetainsEarlierFailureAndProtectsRawEvidence(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "diagnose", "repo"))
	failed := failDiagnosticThread(t, s, th, "interrupted", "agent_server_interrupted")
	th = completeThreadFixture(t, s, th, "continued")
	d, err := s.diagnoseThread(t.Context(), api.Request{WorkspaceID: th.WorkspaceID, ConversationID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	if d.ExecutionState != "failed" || d.BlockerCode != "failed" || d.BoardColumn != "blocked" || d.LastTurnStatus != "succeeded" {
		t.Fatalf("later success replaced the aggregate: %+v", d)
	}
	if d.FailedTurnCount != 1 || len(d.FailedTurns) != 1 || d.FailedTurns[0].ID != failed || d.FailedTurns[0].FailureCode != "agent_server_interrupted" {
		t.Fatalf("failure evidence lost: %+v", d)
	}
	if d.Delivery == nil || !slices.Contains(d.Delivery.MissingEvidence, "repository_snapshot") || d.Delivery.TestsStatus != "not_run" {
		t.Fatalf("delivery gaps lost: %+v", d.Delivery)
	}
	if d.PublicationReceipts != 0 || len(d.Repositories) != 1 || !slices.Contains(d.Repositories[0].RegistrationIssues, "missing_branch") {
		t.Fatalf("publication facts mixed with execution: %+v", d)
	}
	encoded, _ := json.Marshal(d)
	for _, forbidden := range []string{"private-marker", "实际交付内容", th.RootPath, "remoteUrl", "failureMessage"} {
		if forbidden != "" && strings.Contains(string(encoded), forbidden) {
			t.Fatalf("diagnostic exposed %q: %s", forbidden, encoded)
		}
	}
}

func failDiagnosticThread(t *testing.T, s *Store, th api.Thread, id, code string) string {
	t.Helper()
	input := threadAcceptance(t, s, th, id)
	a, _, err := s.Accept(t.Context(), input, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "failed", ErrorCode: code, Text: "private-marker /home/private token=private-marker"}); err != nil {
		t.Fatal(err)
	}
	return a.Turn.ID
}

func TestThreadDiagnosticFiltersOtherGenerationsAndLimitsEvidence(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "diagnostic-generations"))
	old := failDiagnosticThread(t, s, th, "old", "agent_server_interrupted")
	if _, err := s.db.ExecContext(t.Context(), `UPDATE turns SET document=json_set(document,'$.executionGeneration',99) WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		failDiagnosticThread(t, s, th, fmt.Sprintf("failed-%d", i), "private-marker")
	}
	th = completeThreadFixture(t, s, th, "latest-success")
	d, err := s.diagnoseThread(t.Context(), api.Request{WorkspaceID: th.WorkspaceID, ConversationID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	if d.CurrentTurnCount != 11 || d.FailedTurnCount != 10 || len(d.FailedTurns) != 8 || len(d.RecentTurns) != 3 || !d.Truncated {
		t.Fatalf("generation or bounds wrong: %+v", d)
	}
	if d.FailedTurns[0].FailureCode != "unclassified" || d.RecentTurns[0].Status != "succeeded" {
		t.Fatalf("raw failure or latest status wrong: %+v", d)
	}
	for _, turn := range d.FailedTurns {
		if turn.ID == old {
			t.Fatal("old generation used as current failure")
		}
	}
}

func TestThreadDiagnosticRPCScopesAndReadOnlyBehavior(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "diagnostic-rpc"))
	server := &Server{store: s, generation: 7}
	q := api.Request{Operation: api.ThreadDiagnosticOperation, WorkspaceID: th.WorkspaceID, ConversationID: th.ID}
	response, err := server.Call(threadRPCContext(t.Context(), "owner"), &q)
	if err != nil || response.Error != "" {
		t.Fatalf("diagnostic RPC failed: %+v %v", response, err)
	}
	if _, err = server.Call(threadRPCContext(t.Context(), "other-owner"), &q); err == nil {
		t.Fatal("another owner read diagnostic")
	}
	for _, mutate := range []func(*api.Request){func(q *api.Request) { q.WorkspaceID = "other-workspace" }, func(q *api.Request) { q.ProjectID = "other-project" }, func(q *api.Request) { q.ConversationID = "missing" }} {
		request := q
		mutate(&request)
		if _, err = s.diagnoseThread(t.Context(), request); !errors.Is(err, ErrNotFound) {
			t.Fatalf("wrong scope: %v", err)
		}
	}
	current, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || string(encode(current)) != string(encode(th)) {
		t.Fatalf("diagnostic changed state: %+v %v", current, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.diagnoseThread(ctx, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestThreadDiagnosticLimitsRepositories(t *testing.T) {
	t.Parallel()
	th := api.Thread{Repositories: make([]api.ThreadRepository, 21)}
	d := projectThreadDiagnostic(th, nil)
	if len(d.Repositories) != 20 || !d.Truncated || d.Repositories[19].Index != 19 {
		t.Fatalf("repository evidence exceeded tool bounds: %+v", d)
	}
}

func TestThreadDiagnosticPublicationRegistrationAndEvidence(t *testing.T) {
	t.Parallel()
	th := api.Thread{Name: "registered", Repositories: []api.ThreadRepository{{RemoteURL: "https://private-marker/repo", Branch: "skybot/registered", BaseBranch: "main", Head: strings.Repeat("a", 40), WorktreePath: "/private-marker"}}, Overview: &api.ThreadOverview{ExecutionState: "succeeded", Blocker: &api.ThreadBlocker{Code: "changes_requested", Owner: "main_agent", Reason: "private-marker"}, LatestDelivery: &api.DeliveryRevision{ExecutionStatus: "failed", MissingEvidence: []string{"final_output", "private-marker"}, Verification: []api.DeliveryVerification{{Name: "tests", Status: "private-marker"}}}}}
	d := projectThreadDiagnostic(th, nil)
	if len(d.Repositories[0].RegistrationIssues) != 0 || d.Repositories[0].RegisteredHead != strings.Repeat("a", 40) || d.Delivery.TestsStatus != "unknown" {
		t.Fatalf("registration or safe status wrong: %+v", d)
	}
	encoded, _ := json.Marshal(d)
	if strings.Contains(string(encoded), "private-marker") {
		t.Fatalf("private content leaked: %s", encoded)
	}
	r := diagnosticRepository(0, "registered", api.ThreadRepository{Branch: "main", BaseBranch: "main"})
	if !slices.Contains(r.RegistrationIssues, "branch_mismatch") || !slices.Contains(r.RegistrationIssues, "branch_equals_base") {
		t.Fatalf("invalid publication branch not identified: %+v", r)
	}
}
