package agentconversation

import (
	"encoding/json"
	"slices"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadDeliveryCapturesObservedVerificationCommands(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	s.SetThreadWorkspace(&capturingThreadWorkspace{changed: true})
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "verif", "repo"))

	a, _, err := s.Accept(t.Context(), threadAcceptance(t, s, th, "verif-turn"), "verif-turn")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	events := []native.Event{
		{Sequence: 1, Kind: "tool", ToolID: "t-read", Title: "read_file", Status: "completed", Data: json.RawMessage(`{"kind":"read","input":"{\"path\":\"main.go\"}"}`)},
		{Sequence: 2, Kind: "tool", ToolID: "t-ls", Title: "ls", Status: "completed", Data: json.RawMessage(`{"kind":"execute","input":"{\"command\":\"git status\"}"}`)},
		{Sequence: 3, Kind: "tool", ToolID: "t-test-1", Title: "Run go test", Status: "in_progress", Data: json.RawMessage(`{"kind":"execute","input":"{\"command\":\"go test ./...\"}"}`)},
		{Sequence: 4, Kind: "tool", ToolID: "t-test-1", Title: "Run go test", Status: "failed"},
		{Sequence: 5, Kind: "tool", ToolID: "t-test-2", Title: "Run go test again", Status: "completed", Data: json.RawMessage(`{"kind":"execute","input":"{\"command\":\"go test ./...\"}"}`)},
		{Sequence: 6, Kind: "tool", ToolID: "t-lint", Title: "Run eslint", Status: "failed", Data: json.RawMessage(`{"kind":"execute","input":"{\"command\":\"pnpm --dir web lint\"}"}`)},
		{Sequence: 7, Kind: "completed", Text: "已修改并验证"},
	}
	for _, ev := range events {
		if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, ev); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := got.Overview.LatestDelivery
	if d == nil {
		t.Fatal("missing latestDelivery")
	}
	for _, v := range d.Verification {
		if v.Name == "tests" && v.Status == "not_run" {
			t.Fatalf("unexpected fallback tests=not_run when verification commands ran: %+v", d.Verification)
		}
	}
	want := []api.DeliveryVerification{
		{Name: "go test ./...", Status: "passed", EvidenceRef: "turn:" + a.Turn.ID + "/event:5"},
		{Name: "pnpm --dir web lint", Status: "failed", EvidenceRef: "turn:" + a.Turn.ID + "/event:6"},
		{Name: "execution", Status: "passed", EvidenceRef: "turn:" + a.Turn.ID},
	}
	if !slices.Equal(d.Verification, want) {
		t.Fatalf("verification=%+v want=%+v", d.Verification, want)
	}
}

func TestThreadDeliveryKeepsNotRunWhenOnlyNonTestCommandsRan(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "no-tests", "repo"))

	a, _, err := s.Accept(t.Context(), threadAcceptance(t, s, th, "no-test-turn"), "no-test-turn")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []native.Event{
		{Sequence: 1, Kind: "tool", ToolID: "t-git", Title: "git status", Status: "completed", Data: json.RawMessage(`{"kind":"execute","input":"{\"command\":\"git status\"}"}`)},
		{Sequence: 2, Kind: "completed", Text: "完成查看"},
	} {
		if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, ev); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := got.Overview.LatestDelivery
	if d == nil || len(d.Verification) < 2 || d.Verification[0].Name != "tests" || d.Verification[0].Status != "not_run" {
		t.Fatalf("expected tests=not_run when no verification command ran, got %+v", d)
	}
}
