package agentsservice

import (
	"context"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"sync"
	"testing"
)

func testOrigin(chat, root string) *automation.MessageOrigin {
	return &automation.MessageOrigin{Provider: "lark", TenantID: "tenant", ConnectionID: "connection", ChatID: chat, RootMessageID: root, MessageID: root, Group: true}
}

type messageIdentityHub struct{ expected string }

func (hub messageIdentityHub) Resolve(ctx context.Context, p iam.Principal, workspace string, ref automation.AgentReference, runtime string) (HubAgent, error) {
	if p.SubjectID != hub.expected {
		return HubAgent{}, ErrForbidden
	}
	return (fixtureHubAgents{}).Resolve(ctx, p, workspace, ref, runtime)
}

func TestMessageRunUsesSenderInsteadOfPublisherThroughoutAdmissionAndRecovery(t *testing.T) {
	store := &memoryStore{}
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{}, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}}
	publisher := principal(iam.WorkspaceMember)
	saved, err := service.Save(t.Context(), publisher, definition(), 0)
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), publisher, "w", saved.ID, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	sender := publisher
	sender.SubjectID = "message-sender"
	service.Agents = messageIdentityHub{expected: sender.SubjectID}
	run, err := service.InvokeFromMessage(t.Context(), sender, "w", saved.ID, published.Definition.Revision, map[string]any{"value": "request"}, "message", testOrigin("chat", "root"))
	if err != nil || run.RunAs != sender.SubjectID || run.CreatedBy != sender.SubjectID || run.Digest != published.Digest {
		t.Fatalf("borrowed publisher identity: %#v %v", run, err)
	}
	if err = service.checkFrozenPlan(t.Context(), "w", run, published); err != nil {
		t.Fatal("sender-bound run cannot dispatch or recover", err)
	}
	wrongExecutor := run
	wrongExecutor.RunAs = publisher.SubjectID
	if err := service.checkFrozenPlan(t.Context(), "w", wrongExecutor, published); !errors.Is(err, ErrForbidden) {
		t.Fatal("message run inherited the publisher's identity", err)
	}
	service.Agents = fixtureHubAgents{}
	manual, err := service.Invoke(t.Context(), sender, "w", saved.ID, published.Definition.Revision, map[string]any{"value": "request"}, "manual")
	if err != nil || manual.RunAs != publisher.SubjectID {
		t.Fatal("non-IM identity changed", manual, err)
	}
	serviceAccount := sender
	serviceAccount.Kind = iam.UserKindService
	if _, err := service.InvokeFromMessage(t.Context(), serviceAccount, "w", saved.ID, published.Definition.Revision, map[string]any{"value": "request"}, "service", testOrigin("chat", "root")); !errors.Is(err, ErrForbidden) {
		t.Fatal("service account impersonated speaker", err)
	}
}

// 相同消息只能受理一次，不同会话即使使用同一发布版本也必须保留独立 Run。
func TestMessageInvocationsFreezeIndependentOrigins(t *testing.T) {
	q := eventQueueFixture(t)
	revision := publishDefinition(t, q, definition())
	p := principal(iam.WorkspaceMember)
	first, err := q.Service.InvokeFromMessage(t.Context(), p, "w", revision.Definition.ID, revision.Definition.Revision, map[string]any{"value": "one"}, "message-a", testOrigin("chat-a", "root-a"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := q.Service.InvokeFromMessage(t.Context(), p, "w", revision.Definition.ID, revision.Definition.Revision, map[string]any{"value": "two"}, "message-b", testOrigin("chat-b", "root-b"))
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.Origin.ChatID != "chat-a" || second.Origin.ChatID != "chat-b" || first.DeliverTo != nil {
		t.Fatal(first, second)
	}
	replay, err := q.Service.InvokeFromMessage(t.Context(), p, "w", revision.Definition.ID, revision.Definition.Revision, map[string]any{"value": "one"}, "message-a", testOrigin("chat-a", "root-a"))
	if err != nil || replay.ID != first.ID {
		t.Fatal(replay, err)
	}
	if _, err = q.Service.InvokeFromMessage(t.Context(), p, "w", revision.Definition.ID, revision.Definition.Revision, map[string]any{"value": "one"}, "message-a", testOrigin("chat-b", "root-b")); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed origin: %v", err)
	}
}

func TestSharedPlanConfirmationSurvivesCrashAndConcurrentMembers(t *testing.T) {
	q := eventQueueFixture(t)
	q.Principal = fixturePrincipals
	revision := publishDefinition(t, q, definition())
	p := principal(iam.WorkspaceMember)
	plan, err := q.Service.PrepareMessagePlan(t.Context(), p, MessagePlan{WorkspaceID: "w", DefinitionID: revision.Definition.ID, Revision: revision.Definition.Revision, Inputs: map[string]any{"value": "discussion result"}, Origin: testOrigin("chat", "root"), DiscussionDigest: "discussion-v1"})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟已认领方案、尚未创建 Run 时进程退出，另一位成员必须沿用第一位确认者。
	if _, err = q.Store.ClaimMessagePlan(t.Context(), plan.ID, p.SubjectID, plan.Origin); err != nil {
		t.Fatal(err)
	}
	other := p
	other.SubjectID = "another-member"
	var wg sync.WaitGroup
	results := make(chan automation.Run, 2)
	failures := make(chan error, 2)
	for _, actor := range []iam.Principal{p, other} {
		wg.Add(1)
		go func(actor iam.Principal) {
			defer wg.Done()
			run, err := q.Service.SubmitMessagePlan(t.Context(), actor, plan.ID, "discussion-v1", testOrigin("chat", "root"))
			if err != nil {
				failures <- err
			} else {
				results <- run
			}
		}(actor)
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	id := ""
	for run := range results {
		if id != "" && id != run.ID {
			t.Fatal("duplicate run")
		}
		id = run.ID
		if run.CreatedBy != p.SubjectID {
			t.Fatal("changed confirmer")
		}
	}
	if id == "" {
		t.Fatal("missing run")
	}
	if _, err = q.Service.SubmitMessagePlan(t.Context(), other, plan.ID, "discussion-v2", testOrigin("chat", "root")); !errors.Is(err, ErrConflict) {
		t.Fatal("stale plan accepted", err)
	}
	if _, err = q.Service.ReadMessagePlan(t.Context(), other, plan.ID, testOrigin("another-chat", "root")); !errors.Is(err, ErrForbidden) {
		t.Fatal("cross-chat plan exposed", err)
	}
}

func TestMessageDeliveryRechecksGenerationAndBothIdentities(t *testing.T) {
	store := &memoryStore{run: automation.Run{ID: "r", Status: "succeeded", WorkspaceID: "w", CreatedBy: "caller", RunAs: "executor", Origin: testOrigin("chat", "root"), ExecutionGeneration: 2}}
	revoked := ""
	svc := Service{Store: store, Principals: func(ctx context.Context, id string) (iam.Principal, error) {
		p, _ := fixturePrincipals(ctx, id)
		if id == revoked {
			p.Memberships = nil
			p.WorkspaceIDs = nil
		}
		return p, nil
	}}
	if err := svc.AuthorizeMessageDelivery(t.Context(), "w", "r", 2, testOrigin("chat", "root")); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"caller", "executor"} {
		revoked = id
		if err := svc.AuthorizeMessageDelivery(t.Context(), "w", "r", 2, testOrigin("chat", "root")); !errors.Is(err, ErrForbidden) {
			t.Fatal(id, err)
		}
	}
	revoked = ""
	if err := svc.AuthorizeMessageDelivery(t.Context(), "w", "r", 1, testOrigin("chat", "root")); !errors.Is(err, ErrForbidden) {
		t.Fatal("old generation accepted")
	}
}
