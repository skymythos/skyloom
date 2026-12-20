package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSavedCloneDiagnosticEvidenceUsesScopedRepositoryQueries(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	jobs := &memoryCloneJobs{}
	for i := range 25 {
		jobs.jobs = append(jobs.jobs, workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: fmt.Sprintf("clone-%d", i), State: workspaceagent.RepositoryCloneFailed, ErrorCode: "clone_failed", Path: "/workspace/repo"},
			UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ConversationID: "conversation-a", URL: "https://secret-user:secret-token@git.example/repo"})
	}
	jobs.jobs = append(jobs.jobs, []workspaceagent.RepositoryCloneRecord{
		{UserID: "user-b", WorkspaceID: "workspace-a", ProjectID: "project-a", ConversationID: "conversation-a"},
		{UserID: "user-a", WorkspaceID: "workspace-b", ProjectID: "project-a", ConversationID: "conversation-a"},
		{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-b", ConversationID: "conversation-b"},
		{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ConversationID: "conversation-b", MachineID: "machine-a"},
	}...)
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{RepositoryCloneJobs: jobs})
	for _, target := range []sandboxdiagnostic.Target{{Kind: "project", ID: "project-a", WorkspaceID: "workspace-a"}, {Kind: "development", ID: "conversation-a", WorkspaceID: "workspace-a"}} {
		evidence, err := app.SavedCloneDiagnosticEvidence(t.Context(), principal, target)
		if err != nil || len(evidence) != 20 {
			t.Fatalf("target=%+v evidence=%d err=%v", target, len(evidence), err)
		}
		for _, item := range evidence {
			if item.Source != "persisted_repository_clone_job" || strings.Contains(item.Text, "secret-") {
				t.Fatalf("unsafe evidence=%+v", item)
			}
			var record workspaceagent.RepositoryCloneJob
			if err := json.Unmarshal([]byte(item.Text), &record); err != nil || record.State != workspaceagent.RepositoryCloneFailed || record.ErrorCode != "clone_failed" {
				t.Fatalf("lost persisted failure=%s err=%v", item.Text, err)
			}
		}
	}
}

type diagnosticEvidenceSource struct {
	workspaceagent.RepositoryCloneJobRepository
	records []workspaceagent.RepositoryCloneRecord
	err     error
}

func (r diagnosticEvidenceSource) ListRepositoryClones(context.Context, string, string, string) ([]workspaceagent.RepositoryCloneRecord, error) {
	return r.records, r.err
}
func (r diagnosticEvidenceSource) ListProjectRepositoryClones(context.Context, string, string, string, string) ([]workspaceagent.RepositoryCloneRecord, error) {
	return r.records, r.err
}

// 仓库查询即使返回越界记录，公开诊断入口也不能将另一用户、Workspace 或机器的证据展示给调用者。
func TestSavedCloneDiagnosticEvidenceRejectsForeignRepositoryResults(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	for _, kind := range []string{"project", "development"} {
		for _, foreign := range []workspaceagent.RepositoryCloneRecord{
			{UserID: "other", WorkspaceID: "workspace-a"},
			{UserID: "user-a", WorkspaceID: "other"},
			{UserID: "user-a", WorkspaceID: "workspace-a", MachineID: "external-machine"},
		} {
			app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{RepositoryCloneJobs: diagnosticEvidenceSource{records: []workspaceagent.RepositoryCloneRecord{foreign}}})
			evidence, err := app.SavedCloneDiagnosticEvidence(t.Context(), principal, sandboxdiagnostic.Target{Kind: kind, ID: "resource-a", WorkspaceID: "workspace-a"})
			if !errors.Is(err, workspaceagent.ErrForbidden) || evidence != nil {
				t.Fatalf("foreign record=%+v evidence=%+v err=%v", foreign, evidence, err)
			}
		}
	}
}

func TestSavedCloneDiagnosticEvidencePreservesAuthorizationAndAvailability(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	target := sandboxdiagnostic.Target{Kind: "project", ID: "project-a", WorkspaceID: "workspace-a"}
	app := &workspaceagent.Application{}
	if evidence, err := app.SavedCloneDiagnosticEvidence(t.Context(), principal, target); err != nil || len(evidence) != 0 {
		t.Fatalf("offline evidence=%+v err=%v", evidence, err)
	}
	if _, err := app.SavedCloneDiagnosticEvidence(t.Context(), iam.Principal{SubjectID: "user-a"}, target); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("workspace authorization=%v", err)
	}
	unavailable := errors.New("clone repository unavailable")
	(*app.RepositoryCloneJobsPtrForTest()) = diagnosticEvidenceSource{err: unavailable}
	if _, err := app.SavedCloneDiagnosticEvidence(t.Context(), principal, target); !errors.Is(err, unavailable) {
		t.Fatalf("repository error=%v", err)
	}
	target.Kind = "task"
	if _, err := app.SavedCloneDiagnosticEvidence(t.Context(), principal, target); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unsupported clone target=%v", err)
	}
}
