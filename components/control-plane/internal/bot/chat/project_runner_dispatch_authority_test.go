package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchMachineLimitPreservesLegacyScope(t *testing.T) {
	for _, state := range []string{"empty", "legacy", "runner", "foreign-org"} {
		t.Run(state, func(t *testing.T) {
			f, repo, q := newDispatchFixture(t)
			scope := workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
			if state == "legacy" || state == "foreign-org" {
				if _, err := f.app.DispatchProjectThread(t.Context(), f.principal, q); err != nil {
					t.Fatal(err)
				}
			}
			if state == "foreign-org" {
				for id, record := range repo.Records {
					record.Operation.OrganizationID = "foreign"
					repo.Records[id] = record
				}
			}
			if state == "runner" {
				if _, err := repo.ClaimRunnerDispatchAuthority(t.Context(), scope); err != nil {
					t.Fatal(err)
				}
			}
			f.app.ResolveProjectDispatchMachine = func(context.Context, string, string, string, string) (string, error) { return "machine", nil }
			var accepted api.Accept
			if err := workspaceagent.ConvertLocal(f.turn, &accepted.Turn); err != nil {
				t.Fatal(err)
			}
			accepted.Conversation.ProjectID = q.ProjectID
			run := native.RunRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ParentConversationID, TurnID: f.turn.ID}
			owner, err := f.app.PrepareRunnerDispatchScope(t.Context(), f.principal, run, accepted)
			if state == "legacy" {
				if err != nil || owner != nil {
					t.Fatalf("legacy machine scope lost compatibility: %+v %v", owner, err)
				}
				if value, exists := repo.RunnerAuthorities[workspaceagent.RunnerAuthorityKeyForTest(scope)]; !exists || value != nil {
					t.Fatal("legacy scope was not fixed to PG")
				}
				return
			}
			if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || owner != nil {
				t.Fatalf("unsupported machine selected: %+v %v", owner, err)
			}
			stored, err := repo.RunnerDispatchAuthority(t.Context(), scope)
			if err != nil || (stored != nil) != (state == "runner") {
				t.Fatalf("unsupported target changed existing owner: %+v %v", stored, err)
			}
		})
	}
}
