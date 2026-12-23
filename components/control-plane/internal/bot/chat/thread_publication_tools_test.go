package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type publicationToolRepository struct {
	*threadToolRepository
	events []workspaceagent.Event
	fail   bool
}

func (r *publicationToolRepository) AppendLocalEvent(_ context.Context, user, workspace, conversation, turn string, event workspaceagent.Event) error {
	if r.fail {
		return workspaceagent.ErrCapabilityUnavailable
	}
	if user != r.project.UserID || workspace != r.project.WorkspaceID || conversation != r.thread.ID || turn != "publish-turn" {
		return workspaceagent.ErrForbidden
	}
	r.events = append(r.events, event)
	return nil
}

type publicationToolPublisher struct {
	calls []workspaceagent.ThreadPublication
	fail  bool
}

func (p *publicationToolPublisher) PublishThreadMergeRequest(_ context.Context, _ string, publication workspaceagent.ThreadPublication) (workspaceagent.ThreadPublicationResult, error) {
	p.calls = append(p.calls, publication)
	if p.fail {
		return workspaceagent.ThreadPublicationResult{}, workspaceagent.ErrCapabilityUnavailable
	}
	return workspaceagent.ThreadPublicationResult{Provider: "github", Number: 7, URL: "https://example.com/a/b/pull/7", Branch: publication.Branch, BaseBranch: publication.BaseBranch, Head: publication.Head}, nil
}

func newPublicationToolFixture(t *testing.T) (*publicationToolRepository, *publicationToolPublisher, iam.Principal, native.RunRequest, api.Accept) {
	t.Helper()
	fixture := newThreadToolFixture(t)
	repository := &publicationToolRepository{threadToolRepository: fixture.repo}
	repository.thread.Context.Project.Repositories = []api.RepositoryBinding{{Directory: "repo", RepositoryURL: "https://example.com/a/b.git", ConnectorID: "company-account"}, {Directory: "other", RepositoryURL: "https://example.com/a/b.git", ConnectorID: "other-account"}}
	repository.thread.Repositories = []api.ThreadRepository{{Path: "repo", RemoteURL: "https://example.com/a/b.git", Branch: "skybot/shared-name", BaseBranch: "main", WorktreePath: "/thread/worktree"}}
	run := native.RunRequest{WorkspaceID: fixture.principal.WorkspaceIDs[0], ConversationID: repository.thread.ID, TurnID: "publish-turn"}
	accepted := api.Accept{Conversation: api.Conversation{ID: run.ConversationID, ThreadID: run.ConversationID, UserID: fixture.principal.SubjectID, WorkspaceID: run.WorkspaceID, ProjectID: repository.project.ID}}
	return repository, &publicationToolPublisher{}, fixture.principal, run, accepted
}

func TestThreadPublicationToolUsesRegisteredScopeAndPersistsTrustedReceipt(t *testing.T) {
	repository, publisher, principal, run, accepted := newPublicationToolFixture(t)
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, ThreadPublisher: publisher}})
	tools, err := worker.LocalThreadPublicationToolsForTest(principal, run, accepted)
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools=%v err=%v", tools, err)
	}
	ctx := iam.WithPrincipal(t.Context(), principal)
	arguments := json.RawMessage(`{"repositoryPath":"repo","head":"1234567890123456789012345678901234567890","title":"Change","body":"Verified"}`)
	output, err := tools[0].Execute(ctx, agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "project_thread_publish__v1", Arguments: arguments})
	if err != nil || len(publisher.calls) != 1 || len(repository.events) != 1 {
		t.Fatalf("output=%s calls=%v events=%v err=%v", output, publisher.calls, repository.events, err)
	}
	if call := publisher.calls[0]; call.ConnectorID != "company-account" || call.RepositoryURL != "https://example.com/a/b.git" || call.Branch != "skybot/shared-name" || call.BaseBranch != "main" {
		t.Fatalf("publication scope=%+v", call)
	}
	if event := repository.events[0]; event.Type != "thread.publication" || string(event.Data) != string(output) || !strings.Contains(string(output), "https://example.com/a/b/pull/7") {
		t.Fatalf("missing trusted receipt: %+v", event)
	}
}

func TestThreadPublicationToolRejectsForeignScopeAndIncompleteRegistration(t *testing.T) {
	for _, test := range []string{"path", "url override", "base override", "branch", "missing remote", "missing base", "project base", "discussion", "archived", "closed", "foreign owner", "foreign turn", "foreign workspace", "revoked", "publisher failure", "receipt failure"} {
		t.Run(test, func(t *testing.T) {
			repository, publisher, principal, run, accepted := newPublicationToolFixture(t)
			worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, ThreadPublisher: publisher}})
			tools, err := worker.LocalThreadPublicationToolsForTest(principal, run, accepted)
			if err != nil {
				t.Fatal(err)
			}
			arguments := map[string]string{"repositoryPath": "repo", "head": strings.Repeat("a", 40), "title": "Change", "body": "Verified"}
			call := agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "project_thread_publish__v1"}
			switch test {
			case "path":
				arguments["repositoryPath"] = "other"
			case "url override":
				arguments["repositoryURL"] = "https://evil.example/repo"
			case "base override":
				arguments["baseBranch"] = "main"
			case "branch":
				repository.thread.Repositories[0].Branch = "main"
			case "missing remote":
				repository.thread.Repositories[0].RemoteURL = ""
			case "missing base":
				repository.thread.Repositories[0].BaseBranch = ""
			case "project base":
				repository.thread.Context.Project.Instructions = "主分支: release/next"
			case "discussion":
				repository.thread.Kind = "discussion"
			case "archived":
				repository.thread.Archived = true
			case "closed":
				repository.thread.State = api.ThreadCleaned
			case "foreign owner":
				repository.thread.Context.Project.UserID = "other"
			case "foreign turn":
				call.TurnID = "other"
			case "foreign workspace":
				call.WorkspaceID = "other"
			case "revoked":
				principal.WorkspaceIDs = nil
			case "publisher failure":
				publisher.fail = true
			case "receipt failure":
				repository.fail = true
			}
			call.Arguments, _ = json.Marshal(arguments)
			if _, err := tools[0].Execute(iam.WithPrincipal(t.Context(), principal), call); err == nil {
				t.Fatal("publication accepted invalid scope or reported unpersisted success")
			}
			if len(repository.events) != 0 {
				t.Fatal("failure persisted a success receipt")
			}
			if test != "publisher failure" && test != "receipt failure" && len(publisher.calls) != 0 {
				t.Fatal("rejected request reached provider")
			}
		})
	}
}

type publicationCapabilityRepository struct {
	*localEventRepository
	projects *threadToolRepository
}

func (r *publicationCapabilityRepository) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	return r.projects.CallProject(ctx, user, request)
}

func TestLocalCapabilitiesExposeThreadPublicationAndFenceCompletedTurn(t *testing.T) {
	repository, publisher, principal, run, accepted := newPublicationToolFixture(t)
	service, _ := workspaceagent.New(repository.threadToolRepository)
	turn, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationID: run.ConversationID, WorkspaceID: run.WorkspaceID, UserID: principal.SubjectID, Text: "publish", IdempotencyKey: "publication-turn", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "publisher", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
	run.TurnID = turn.Turn.ID
	bridge := &localCapabilityBridge{}
	events := &localEventRepository{Repository: repository.threadToolRepository}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: &publicationCapabilityRepository{localEventRepository: events, projects: repository.threadToolRepository}, ThreadPublisher: publisher, Principals: &capabilityPrincipalResolver{principal: principal}, SessionCapabilities: bridge}})
	_, _, closeBridge, err := worker.LocalCapabilities(t.Context(), principal, run, accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	tool := localTool(bridge.tools, "project_thread_publish__v1")
	call := agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "project_thread_publish__v1", Arguments: json.RawMessage(`{"repositoryPath":"repo","head":"1234567890123456789012345678901234567890","title":"Change","body":"Verified"}`)}
	if _, err = tool.Execute(t.Context(), call); err != nil || len(publisher.calls) != 1 {
		t.Fatalf("MCP publication failed: %v", err)
	}
	detail, err := repository.GetConversation(t.Context(), principal.SubjectID, run.WorkspaceID, run.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Cancel(t.Context(), principal.SubjectID, run.WorkspaceID, run.ConversationID, run.TurnID, detail.Turns[0].Revision, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = tool.Execute(t.Context(), call); err == nil || len(publisher.calls) != 1 {
		t.Fatalf("stopped turn retained publication capability: %v", err)
	}
}

func TestThreadPublicationToolIsAbsentOutsideCurrentThreadAndMissingPublisherBlocks(t *testing.T) {
	repository, _, principal, run, accepted := newPublicationToolFixture(t)
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository}})
	for _, threadID := range []string{"", "other-thread"} {
		accepted.Conversation.ThreadID = threadID
		tools, err := worker.LocalThreadPublicationToolsForTest(principal, run, accepted)
		if err != nil || len(tools) != 0 {
			t.Fatalf("non-Thread received publication: %v %v", tools, err)
		}
	}
	accepted.Conversation.ThreadID = run.ConversationID
	tools, err := worker.LocalThreadPublicationToolsForTest(principal, run, accepted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tools[0].Execute(iam.WithPrincipal(t.Context(), principal), agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "project_thread_publish__v1", Arguments: json.RawMessage(`{"repositoryPath":"repo","head":"1234567890123456789012345678901234567890","title":"Change","body":"Verified"}`)})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || len(repository.events) != 0 {
		t.Fatalf("missing publisher did not block: %v", err)
	}
}
