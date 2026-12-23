package agentsservice

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestAutomationGitUsesCurrentRunOwnerAndFailsClosed(t *testing.T) {
	p := principal(iam.WorkspaceAdmin)
	s := Service{Principals: func(context.Context, string) (iam.Principal, error) { return p, nil }}
	calls := 0
	s.GitCredentials = func(_ context.Context, current iam.Principal) ([]agentbot.GitCredential, error) {
		calls++
		if current.SubjectID != p.SubjectID {
			t.Fatal("used another actor")
		}
		return []agentbot.GitCredential{{Token: "private-test-token"}}, nil
	}
	run := automation.Run{RunAs: p.SubjectID, WorkspaceID: p.WorkspaceIDs[0]}
	request := automation.ExecuteRequest{Revision: automation.Revision{Definition: automation.Definition{Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "scan"}}}}}}
	if err := s.prepareExecutionGit(t.Context(), run, &request); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(request.Nodes) != 1 || len(request.Nodes[0].GitCredentials) != 1 {
		t.Fatal("credential not materialized")
	}
	s.GitCredentials = func(context.Context, iam.Principal) ([]agentbot.GitCredential, error) {
		return nil, errors.New("revoked")
	}
	if err := s.prepareExecutionGit(t.Context(), run, &request); err == nil {
		t.Fatal("revoked credential accepted")
	}
}
