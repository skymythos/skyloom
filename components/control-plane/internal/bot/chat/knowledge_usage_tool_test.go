package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type knowledgeUsageFixture struct {
	workspaceagent.KnowledgeWorkspace
	requests []knowledge.SessionQualityUsageRequest
	err      error
}

func (f *knowledgeUsageFixture) ReportSessionUsage(_ context.Context, _ knowledge.Principal, req knowledge.SessionQualityUsageRequest) (knowledge.QualityReceipt, error) {
	f.requests = append(f.requests, req)
	return knowledge.QualityReceipt{ID: req.ReportID, Status: "accepted"}, f.err
}

func TestKnowledgeUsageToolBindsAcceptedTurnAndRejectsAnotherTurn(t *testing.T) {
	fixture := &knowledgeUsageFixture{}
	resolver := &workspaceagent.KnowledgeTools{Service: fixture}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	turn := workspaceagent.Turn{ID: "turn-a", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"}
	tools, _, err := resolver.ResolveKnowledgeTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	tool := localTool(tools, workspaceagent.KnowledgeUsageReportName)
	call := agentruntime.RuntimeToolCall{Name: workspaceagent.KnowledgeUsageReportName, WorkspaceID: "workspace-a", TurnID: "turn-a", Arguments: json.RawMessage(`{"reportId":"report-a","evidenceId":"evidence-a","helpfulness":"helpful","uses":[],"issueCodes":[]}`)}
	ctx := iam.WithPrincipal(t.Context(), principal)
	output, err := tool.Execute(ctx, call)
	if err != nil || knowledgeOutput(t, output)["status"] != "accepted" || len(fixture.requests) != 1 {
		t.Fatalf("usage report failed: %s, %v", output, err)
	}
	request := fixture.requests[0]
	if request.ConversationID != "conversation-a" || request.TurnID != "turn-a" || request.WorkspaceID != "workspace-a" || request.Skill != "skymythos-kg-query" {
		t.Fatalf("unbound usage report: %+v", request)
	}
	call.TurnID = "turn-b"
	if _, err = tool.Execute(ctx, call); err == nil || len(fixture.requests) != 1 {
		t.Fatal("usage tool crossed accepted Turn")
	}
	marketTools, _, err := resolver.ResolveWorkspaceKnowledgeTools(ctx, principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range marketTools {
		if tool.Definition().ProviderName() == workspaceagent.KnowledgeUsageReportName {
			t.Fatal("stateless Marketplace connection received a Turn reporting capability")
		}
	}
}

func TestKnowledgeUsageToolPreservesBusinessAndStorageFailures(t *testing.T) {
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	for _, candidate := range []error{knowledge.ErrForbidden, errors.New("persist failed")} {
		fixture := &knowledgeUsageFixture{err: candidate}
		tools, _, err := (&workspaceagent.KnowledgeTools{Service: fixture}).ResolveKnowledgeTools(t.Context(), principal, workspaceagent.Turn{ID: "turn", ConversationID: "conversation", WorkspaceID: "workspace", UserID: "user"})
		if err != nil {
			t.Fatal(err)
		}
		output, err := localTool(tools, workspaceagent.KnowledgeUsageReportName).Execute(iam.WithPrincipal(t.Context(), principal), agentruntime.RuntimeToolCall{Name: workspaceagent.KnowledgeUsageReportName, TurnID: "turn", WorkspaceID: "workspace", Arguments: json.RawMessage(`{"reportId":"r","evidenceId":"e","helpfulness":"unknown","uses":[],"issueCodes":[]}`)})
		if errors.Is(candidate, knowledge.ErrForbidden) {
			if err != nil || knowledgeOutput(t, output)["code"] != "knowledge.forbidden" {
				t.Fatalf("business rejection hidden: %s, %v", output, err)
			}
		} else if err == nil {
			t.Fatalf("storage failure swallowed: %s, %v", output, err)
		}
	}
}
