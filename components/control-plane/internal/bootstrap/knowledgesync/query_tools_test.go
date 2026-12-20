package knowledgesync

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

type RecallSearcherFixture struct {
	calls []knowledge.Principal
}

func (fixture *RecallSearcherFixture) Search(_ context.Context, principal knowledge.Principal, _ string, _ int) ([]knowledge.SearchHit, error) {
	fixture.calls = append(fixture.calls, principal)
	if principal.CanAccessOrganization("org-a") && principal.CanAccessWorkspace("workspace-a") {
		return []knowledge.SearchHit{{KnowledgeBaseID: "knowledge-a", DocumentRevisionID: "revision-a", DocumentID: "document-a", ChunkID: "chunk-a", Title: "Runbook"}}, nil
	}
	return nil, nil
}

type sessionRecallFixture struct {
	RecallSearcherFixture
	request knowledge.SessionRecallRequest
	actor   knowledge.Principal
	err     error
}

func (f *sessionRecallFixture) RecallSession(_ context.Context, actor knowledge.Principal, req knowledge.SessionRecallRequest) (knowledge.SessionRecallResult, error) {
	f.request, f.actor = req, actor
	return knowledge.SessionRecallResult{EvidenceID: "evidence-a", Hits: []knowledge.SearchHit{{KnowledgeBaseID: req.KnowledgeBaseID, DocumentID: "doc-a", DocumentRevisionID: "rev-a", ChunkID: "chunk-a"}}, Count: 1}, f.err
}

func TestKnowledgeRecallRuntimeUsesFrozenScopeAndReturnsEvidence(t *testing.T) {
	t.Parallel()
	f := &sessionRecallFixture{}
	registry, err := workspaceagent.NewQueryToolRegistry(RecallRegistration(f))
	if err != nil {
		t.Fatal(err)
	}
	authorizer, _ := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: "knowledge_recall", Version: "v1"})
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{UserID: "user-a", WorkspaceID: "workspace-a", OrganizationID: "org-a", Role: iam.WorkspaceMember}}}
	ctx := iam.WithPrincipal(t.Context(), principal)
	queries, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{WorkspaceID: "workspace-a", TurnID: "turn-a", ConversationID: "conversation-a", KnowledgeBaseID: "base-a", ExecutionKind: "assistant_chat"})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: queries})
	if err != nil {
		t.Fatal(err)
	}
	call := agentruntime.RuntimeToolCall{Name: "knowledge_recall__v1", TurnID: "turn-a", WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"query":"  权限边界  "}`)}
	output, err := tools[0].Execute(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if json.Unmarshal(output, &result) != nil || result["status"] != "ok" || result["evidenceId"] != "evidence-a" {
		t.Fatalf("missing evidence result: %s", output)
	}
	if f.request.KnowledgeBaseID != "base-a" || f.request.ConversationID != "conversation-a" || f.request.TurnID != "turn-a" || f.request.Query != "权限边界" || f.request.Limit != 5 || f.actor.SubjectID != "user-a" {
		t.Fatalf("wrong domain binding: %+v / %+v", f.request, f.actor)
	}
	call.Arguments = json.RawMessage(`{"query":"权限边界","knowledgeBaseId":"base-b"}`)
	if _, err = tools[0].Execute(ctx, call); err == nil {
		t.Fatal("model expanded pinned Knowledge Base")
	}
}

func TestKnowledgeRecallReportsBusinessFailureWithoutInventingEmptyResults(t *testing.T) {
	t.Parallel()
	for _, candidate := range []error{knowledge.ErrReleasePending, knowledge.ErrBackendUnavailable, knowledge.ErrRuntimeNotConfigured, knowledge.ErrForbidden, knowledge.ErrNotFound, knowledge.ErrInvalid} {
		output, err := knowledgeRecallFailure(candidate)
		var result map[string]any
		if err != nil || json.Unmarshal(output, &result) != nil || result["status"] != "error" || result["code"] == "" || result["hits"] != nil {
			t.Fatalf("business failure was hidden: %s, %v", output, err)
		}
	}
	for _, candidate := range []error{context.Canceled, context.DeadlineExceeded, errors.New("store unavailable")} {
		if _, err := knowledgeRecallFailure(candidate); !errors.Is(err, candidate) {
			t.Fatalf("lost infrastructure failure: %v", err)
		}
	}
}

func TestAssistantKnowledgeSkillContainsReadableVersionedPackage(t *testing.T) {
	t.Parallel()
	first, err := appassistant.KnowledgeSkill()
	if err != nil || first.ID != "builtin:skymythos-kg-query" || first.Version != "1.3.0" || first.Digest == "" {
		t.Fatalf("missing built-in identity: %+v, %v", first, err)
	}
	var found bool
	for _, file := range first.Files {
		if file.Path == "SKILL.md" {
			found = len(file.Content) > 0
			file.Content[0] ^= 1
		}
	}
	second, err := appassistant.KnowledgeSkill()
	if err != nil || !found || second.Files[0].Content[0] == first.Files[0].Content[0] {
		t.Fatal("assistant package aliases another Turn")
	}
}
