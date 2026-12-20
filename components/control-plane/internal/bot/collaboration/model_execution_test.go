package collaboration_test

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestDefaultModelMemberBindingPrecedenceAndFailures(t *testing.T) {
	s, p, _ := newManagedExecutionTestService(t)
	agent := collaboration.AgentLock{ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "agent-models", Model: "reviewer"}}}
	collaboration.SetResolveModelExecutionBinding(s, func(_ context.Context, got identity.Principal, workspace string, model assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
		if got.SubjectID != p.SubjectID || workspace != "workspace-a" || model.Model != "reviewer" {
			t.Fatalf("scope=%+v %s model=%+v", got, workspace, model)
		}
		return collaboration.ExecutionBinding{RuntimeID: "pi", GatewayID: model.GatewayID, Model: model.Model}, nil
	})
	binding, err := collaboration.MemberExecutionBinding(t.Context(), s, p, "workspace-a", agent, nil)
	if err != nil || binding.RuntimeID != "pi" || binding.Model != "reviewer" {
		t.Fatalf("binding=%+v err=%v", binding, err)
	}
	explicit := &collaboration.ExecutionBinding{RuntimeID: "claude", GatewayID: "explicit", Model: "explicit"}
	if _, err = collaboration.MemberExecutionBinding(t.Context(), s, p, "workspace-a", agent, explicit); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("explicit override accepted: %v", err)
	}
	same := *binding
	if _, err = collaboration.MemberExecutionBinding(t.Context(), s, p, "workspace-a", agent, &same); err != nil {
		t.Fatalf("matching binding refused: %v", err)
	}
	collaboration.SetResolveModelExecutionBinding(s, nil)
	for _, explicit := range []*collaboration.ExecutionBinding{nil, &same} {
		if _, err = collaboration.MemberExecutionBinding(t.Context(), s, p, "workspace-a", agent, explicit); !errors.Is(err, collaboration.ErrExecutionBindingRequired) {
			t.Fatalf("missing callback with explicit=%+v: %v", explicit, err)
		}
	}
	collaboration.SetResolveModelExecutionBinding(s, func(context.Context, identity.Principal, string, assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
		return collaboration.ExecutionBinding{}, collaboration.ErrPersonalCredentialRequired
	})
	if _, err = collaboration.MemberExecutionBinding(t.Context(), s, p, "workspace-a", agent, nil); !errors.Is(err, collaboration.ErrPersonalCredentialRequired) {
		t.Fatalf("failure=%v", err)
	}
}

// 新成员冻结 Agent 自己的模型与 CLI；恢复同一成员时目录变更不能重新绑定。
func TestPrepareDirectMemberFreezesAgentDefaultModelOnce(t *testing.T) {
	s, p, _ := newManagedExecutionTestService(t)
	market := collaboration.GetMarketplace(s).(*assetlibrary.Service)
	content := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"model-member","description":"Uses a default model for direct members.","version":"1.0.0","instructions":"Review.","defaultModel":{"gatewayId":"agent-models","model":"reviewer"}}`)
	created, err := market.Create(t.Context(), p, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "model-member", DisplayName: "Model Member", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	published, err := market.Publish(t.Context(), p, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	calls, runtime := 0, "pi"
	collaboration.SetResolveModelExecutionBinding(s, func(_ context.Context, _ identity.Principal, _ string, model assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
		calls++
		return collaboration.ExecutionBinding{RuntimeID: runtime, GatewayID: model.GatewayID, Model: model.Model}, nil
	})
	collaboration.SetValidateExecutionBinding(s, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	q := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: published.ID, ReleaseVersion: "1.0.0", IdempotencyKey: "member-model"}
	first, err := s.PrepareDirectMember(t.Context(), p, q, nil)
	if err != nil || first.ExecutionBinding == nil || first.ExecutionBinding.RuntimeID != "pi" || first.ExecutionBinding.Model != "reviewer" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	runtime = "codex"
	second, err := s.PrepareDirectMember(t.Context(), p, q, nil)
	if err != nil || first.ID != second.ID || second.ExecutionBinding.RuntimeID != "pi" || calls != 1 {
		t.Fatalf("second=%+v calls=%d err=%v", second, calls, err)
	}
	q.IdempotencyKey, q.FreshBinding = "new-execution", true
	third, err := s.PrepareDirectMember(t.Context(), p, q, nil)
	if err != nil || third.ExecutionBinding.RuntimeID != "codex" || calls != 2 {
		t.Fatalf("third=%+v calls=%d err=%v", third, calls, err)
	}
}

func TestMemberWithoutDefaultModelRequiresValidConversationBinding(t *testing.T) {
	legacy := &assetlibrary.ManagedRoleSpec{}
	valid := &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "main", Model: "owner-main"}
	for _, tc := range []struct {
		name     string
		role     *assetlibrary.ManagedRoleSpec
		explicit *collaboration.ExecutionBinding
		wantErr  error
	}{
		{name: "missing managed role", explicit: valid, wantErr: collaboration.ErrExecutionBindingRequired},
		{name: "missing binding", role: legacy, wantErr: collaboration.ErrExecutionBindingRequired},
		{name: "missing runtime", role: legacy, explicit: &collaboration.ExecutionBinding{GatewayID: "main", Model: "owner-main"}, wantErr: collaboration.ErrExecutionBindingRequired},
		{name: "missing model", role: legacy, explicit: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "main"}, wantErr: collaboration.ErrExecutionBindingRequired},
		{name: "valid inherited binding", role: legacy, explicit: valid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &collaboration.Service{}
			binding, err := collaboration.MemberExecutionBinding(t.Context(), s, identity.Principal{}, "workspace-a", collaboration.AgentLock{ManagedRole: tc.role}, tc.explicit)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("binding=%+v error=%v, want %v", binding, err, tc.wantErr)
			}
			if err == nil && (binding == nil || !binding.Equal(*valid)) {
				t.Fatalf("inherited binding changed: %+v", binding)
			}
		})
	}
}

func TestPrepareDirectMemberConversationBindingChecksModelAuthority(t *testing.T) {
	s, p, _ := newManagedExecutionTestService(t)
	market := collaboration.GetMarketplace(s).(*assetlibrary.Service)
	content := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"legacy-member","description":"Inherits a session model.","version":"1.0.0","instructions":"Review."}`)
	created, err := market.Create(t.Context(), p, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "legacy-member", DisplayName: "Legacy Member", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	published, err := market.Publish(t.Context(), p, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	q := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: published.ID, ReleaseVersion: "1.0.0", IdempotencyKey: "legacy-member"}
	binding := &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "main", Model: "owner-main"}
	collaboration.SetResolveModelExecutionBinding(s, nil)
	collaboration.SetValidateExecutionBinding(s, nil)
	if _, err = s.PrepareDirectMember(t.Context(), p, q, binding); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("missing model authority accepted: %v", err)
	}
	calls := 0
	collaboration.SetValidateExecutionBinding(s, func(_ context.Context, got identity.Principal, workspace string, gotBinding collaboration.ExecutionBinding) error {
		calls++
		if got.SubjectID != p.SubjectID || workspace != q.WorkspaceID || !gotBinding.Equal(*binding) {
			t.Fatalf("model authority scope=%+v workspace=%s binding=%+v", got, workspace, gotBinding)
		}
		return collaboration.ErrForbidden
	})
	if _, err = s.PrepareDirectMember(t.Context(), p, q, binding); !errors.Is(err, collaboration.ErrForbidden) || calls != 1 {
		t.Fatalf("model authority refusal lost: calls=%d err=%v", calls, err)
	}
	collaboration.SetValidateExecutionBinding(s, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	session, err := s.PrepareDirectMember(t.Context(), p, q, binding)
	if err != nil || session.ExecutionBinding == nil || !session.ExecutionBinding.Equal(*binding) {
		t.Fatalf("valid inherited binding=%+v error=%v", session.ExecutionBinding, err)
	}
}
