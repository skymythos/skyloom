package application

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type learningPrincipalsFake struct{ p iam.Principal }

func (f *learningPrincipalsFake) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return f.p, nil
}

type learningChatFake struct {
	detail workspaceagent.ConversationDetail
	err    error
}

func (f *learningChatFake) GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	return f.detail, f.err
}

type learningLocalFake struct {
	source      api.LearningSource
	acks, reads int
	ackErr      error
}

func (f *learningLocalFake) PendingLearning(context.Context, string) ([]api.LearningSource, error) {
	return []api.LearningSource{f.source}, nil
}
func (f *learningLocalFake) CompleteLearning(context.Context, string, api.LearningSource) error {
	f.acks++
	return f.ackErr
}
func (f *learningLocalFake) LearningText(context.Context, string, api.LearningSource) (string, error) {
	f.reads++
	return "仅处理时读取", nil
}

type learningMemoryFake struct {
	personalmemory.Service
	request personalmemory.CaptureEvidenceRequest
	err     error
}

func (f *learningMemoryFake) CaptureEvidence(_ context.Context, _ iam.Principal, q personalmemory.CaptureEvidenceRequest) (personalmemory.MemoryEvidence, error) {
	f.request = q
	return personalmemory.MemoryEvidence{}, f.err
}

func TestConversationLearningEnqueuesReferencesAndRechecksSource(t *testing.T) {
	t.Parallel()
	principals := &learningPrincipalsFake{p: iam.Principal{SubjectID: "u", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "c", WorkspaceID: "ws", UserID: "u", Type: workspaceagent.ConversationTypeAgentSession, ProjectID: "p"}}}
	local := &learningLocalFake{source: api.LearningSource{WorkspaceID: "ws", ConversationID: "c", TurnID: "t", ProjectID: "p"}}
	memory := &learningMemoryFake{}
	learner := conversationLearning{local: local, chat: chat, principals: principals, memory: memory}
	if err := learner.reconcile(t.Context(), "u"); err != nil {
		t.Fatal(err)
	}
	if local.acks != 1 || local.reads != 0 || memory.request.Content != "" || memory.request.ProjectID != "p" || memory.request.Source.URI != "conversation:c/turn:t" {
		t.Fatalf("local=%+v request=%+v", local, memory.request)
	}
	evidence := personalmemory.MemoryEvidence{UserID: "u", WorkspaceID: "ws", ProjectID: "p", Scope: personalmemory.ScopeConversation, ScopeID: "c", Source: memory.request.Source}
	if text, err := learner.LoadEvidence(t.Context(), evidence); err != nil || text == "" || local.reads != 1 {
		t.Fatalf("text=%q err=%v", text, err)
	}
	chat.err = workspaceagent.ErrForbidden
	if _, err := learner.LoadEvidence(t.Context(), evidence); err == nil || local.reads != 1 {
		t.Fatal("revoked source was read")
	}
	chat.err = nil
	evidence.ProjectID = "other"
	if _, err := learner.LoadEvidence(t.Context(), evidence); err == nil || local.reads != 1 {
		t.Fatal("project scope moved")
	}
	memory.err = errors.New("file unavailable")
	if err := learner.reconcile(t.Context(), "u"); err == nil || local.acks != 1 {
		t.Fatal("acknowledged failed enqueue")
	}
}

func TestConversationLearningSkipsRevokedAndDiscardsMovedSourcesButRetainsTransientFailure(t *testing.T) {
	t.Parallel()
	principal := &learningPrincipalsFake{p: iam.Principal{SubjectID: "u", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "c", WorkspaceID: "ws", UserID: "u", Type: workspaceagent.ConversationTypeAgentSession, ProjectID: "p"}}}
	local := &learningLocalFake{source: api.LearningSource{WorkspaceID: "ws", ConversationID: "c", TurnID: "t", ProjectID: "p"}}
	learner := conversationLearning{local: local, chat: chat, principals: principal, memory: &learningMemoryFake{}}
	principal.p.WorkspaceIDs = []string{"other"}
	if err := learner.reconcile(t.Context(), "u"); err != nil || local.acks != 0 {
		t.Fatalf("revoked ack=%d err=%v", local.acks, err)
	}
	principal.p.WorkspaceIDs = []string{"ws"}
	chat.detail.Conversation.ProjectID = "moved"
	if err := learner.reconcile(t.Context(), "u"); err != nil || local.acks != 1 {
		t.Fatalf("moved ack=%d err=%v", local.acks, err)
	}
	chat.detail.Conversation.ProjectID = "p"
	chat.err = workspaceagent.ErrNotFound
	if err := learner.reconcile(t.Context(), "u"); err != nil || local.acks != 2 {
		t.Fatalf("deleted ack=%d err=%v", local.acks, err)
	}
	chat.err = errors.New("temporary transport failure")
	if err := learner.reconcile(t.Context(), "u"); err == nil || local.acks != 2 {
		t.Fatalf("transient ack=%d err=%v", local.acks, err)
	}
}

type learningOwnersFake struct {
	records []developmentenvironment.PersonalEnvironment
	err     error
}

func (f learningOwnersFake) ListPersonalEnvironments(context.Context) ([]developmentenvironment.PersonalEnvironment, error) {
	return f.records, f.err
}

func TestConversationLearningCollectorReportsFailuresAndRetriesUnacknowledgedSources(t *testing.T) {
	t.Parallel()
	dependencyError := errors.New("private source body and token")
	if stage, err := collectConversationLearning(t.Context(), learningOwnersFake{err: dependencyError}, conversationLearning{}); stage != "list_environments" || !errors.Is(err, dependencyError) {
		t.Fatalf("environment failure hidden: stage=%s err=%v", stage, err)
	}
	principal := &learningPrincipalsFake{p: iam.Principal{SubjectID: "u", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "c", WorkspaceID: "ws", UserID: "u", Type: workspaceagent.ConversationTypeAgentSession, ProjectID: "p"}}}
	local := &learningLocalFake{source: api.LearningSource{WorkspaceID: "ws", ConversationID: "c", TurnID: "t", ProjectID: "p"}}
	memory := &learningMemoryFake{err: dependencyError}
	learning := conversationLearning{local: local, chat: chat, principals: principal, memory: memory}
	owners := learningOwnersFake{records: []developmentenvironment.PersonalEnvironment{{UserID: "u", DesiredState: developmentenvironment.DesiredRunning}}}
	if stage, err := collectConversationLearning(t.Context(), owners, learning); stage != "collect_sources" || !errors.Is(err, dependencyError) || local.acks != 0 {
		t.Fatalf("capture failure hidden or acknowledged: stage=%s err=%v acks=%d", stage, err, local.acks)
	}
	memory.err = nil
	if _, err := collectConversationLearning(t.Context(), owners, learning); err != nil || local.acks != 1 {
		t.Fatalf("retained source not retried: err=%v acks=%d", err, local.acks)
	}
}

func TestConversationLearningLogsSafeFailureTransitionsAndRecovery(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	last := observeConversationLearning(logger, "", "collect_sources", errors.New("private source body and token"))
	first := output.Len()
	last = observeConversationLearning(logger, last, "collect_sources", errors.New("different private payload"))
	if output.Len() != first {
		t.Fatal("unchanged failure produced repeated logs")
	}
	last = observeConversationLearning(logger, last, "list_environments", context.DeadlineExceeded)
	last = observeConversationLearning(logger, last, "collect_sources", nil)
	if last != "" || !strings.Contains(output.String(), "dependency_failure") || !strings.Contains(output.String(), "timeout") || !strings.Contains(output.String(), "recovered") || strings.Contains(output.String(), "private") || strings.Contains(output.String(), "payload") {
		t.Fatalf("unsafe or incomplete transition logs: %s", output.String())
	}
	recovered := output.Len()
	observeConversationLearning(logger, last, "collect_sources", nil)
	if output.Len() != recovered {
		t.Fatal("healthy polling produced repeated recovery logs")
	}
}

func TestNextLearningPollDelayUsesBoundedExponentialBackoff(t *testing.T) {
	t.Parallel()
	cases := []struct {
		base, limit time.Duration
		failures    int
		want        time.Duration
	}{
		{0, time.Second, 0, 0},
		{learningPollBase, 0, 0, learningPollBase},
		{learningPollBase, learningPollMax, -1, 5 * time.Second},
		{learningPollBase, learningPollMax, 0, 5 * time.Second},
		{learningPollBase, learningPollMax, 1, 10 * time.Second},
		{learningPollBase, learningPollMax, 2, 20 * time.Second},
		{learningPollBase, learningPollMax, 3, 40 * time.Second},
		{learningPollBase, learningPollMax, 4, 60 * time.Second},
		{learningPollBase, learningPollMax, 10, 60 * time.Second},
	}
	for _, tc := range cases {
		if got := nextLearningPollDelay(tc.base, tc.limit, tc.failures); got != tc.want {
			t.Fatalf("base=%v limit=%v failures=%d got=%v want=%v", tc.base, tc.limit, tc.failures, got, tc.want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	runLearningLoop(ctx, time.Millisecond, 4*time.Millisecond, func(context.Context) (string, error) {
		calls++
		switch calls {
		case 1:
			return "collect_sources", errors.New("failure")
		case 2:
			return "collect_sources", nil
		default:
			cancel()
			return "collect_sources", nil
		}
	})
	if calls != 3 {
		t.Fatalf("loop calls=%d, want 3 (failure -> recovery -> cancel)", calls)
	}
	waitCtx, stopWait := context.WithCancel(t.Context())
	stopWait()
	if waitLearningPollDelay(waitCtx, time.Second) {
		t.Fatal("cancelled context returned true from waitLearningPollDelay")
	}
}
