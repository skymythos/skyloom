package edition

import (
	"context"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	memoryengine "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
	"net/http"
)

type AuthorizerHandle struct {
	Authorizer               rbac.Authorizer
	RoleLoader               iam.RoleBindingLoader
	InvitationAcceptedBinder iam.InvitationAcceptedBinder
	ExternalLoginBinder      iam.ExternalLoginBinder
	MemberRemovedCleaner     iam.WorkspaceMemberRemovedCleaner
	UserDeletedCleaner       iam.UserDeletedCleaner
	WorkspaceRoles           httpidentity.WorkspaceRoleExtension
	MountRoutes              func(mux *http.ServeMux, protect func(http.Handler) http.Handler)
	RunSync                  func(ctx context.Context)
	SetNotifier              func(fn func(ctx context.Context, userIDs []string, workspaceID string))
}

// BindIdentity attaches optional RBAC loaders, binders, and lifecycle cleaners onto the identity service.
func (h AuthorizerHandle) BindIdentity(svc *iam.Service) error {
	for _, fn := range []func() error{
		func() error {
			return bindIfSet(h.RoleLoader != nil, func() error { return svc.SetRoleBindingLoader(h.RoleLoader) })
		},
		func() error {
			return bindIfSet(h.InvitationAcceptedBinder != nil, func() error { return svc.SetInvitationAcceptedBinder(h.InvitationAcceptedBinder) })
		},
		func() error {
			return bindIfSet(h.ExternalLoginBinder != nil, func() error { return svc.SetExternalLoginBinder(h.ExternalLoginBinder) })
		},
		func() error {
			return bindIfSet(h.MemberRemovedCleaner != nil, func() error { return svc.SetWorkspaceMemberRemovedCleaner(h.MemberRemovedCleaner) })
		},
		func() error {
			return bindIfSet(h.UserDeletedCleaner != nil, func() error { return svc.SetUserDeletedCleaner(h.UserDeletedCleaner) })
		},
	} {
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

func bindIfSet(set bool, apply func() error) error {
	if !set {
		return nil
	}
	return apply()
}

const (
	CE = "ce"
	EE = "ee"
)

type SecretVaultHandle interface {
	managed.SandboxPlaceholderVault
	environmentconfig.ManagedVariableVault
}

func ResolveManagedSpecMemoryScope(spec *managed.RunSpec) memoryengine.ScopeInput {
	return autopilotservice.ResolveManagedRunSpecMemoryScope(spec)
}

type managedAgentReceiptAdapter struct {
	svc *autopilotservice.Service
}

func AdaptManagedAgentReceipt(svc *autopilotservice.Service) workspaceagent.ResourceManagedAgentReader {
	if svc == nil {
		return nil
	}
	return managedAgentReceiptAdapter{svc: svc}
}

func (a managedAgentReceiptAdapter) GetManagedAgentOwner(ctx context.Context, p iam.Principal, workspaceID, agentID string) (string, string, string, error) {
	agent, err := a.svc.GetAgent(ctx, p, workspaceID, agentID)
	if err != nil {
		return "", "", "", err
	}
	return agent.ID, agent.WorkspaceID, agent.CreatedBy, nil
}

type GroupChatMemoryPort interface {
	Memories(context.Context, iam.Principal, string) ([]groupchat.Memory, error)
	Remember(context.Context, iam.Principal, groupchat.RememberRequest) (groupchat.Memory, error)
}

type groupMemoryServiceAdapter struct {
	inner GroupChatMemoryPort
}

func AdaptGroupMemoryService(inner GroupChatMemoryPort) workspaceagent.GroupMemoryService {
	if inner == nil {
		return nil
	}
	return groupMemoryServiceAdapter{inner: inner}
}

func (a groupMemoryServiceAdapter) Memories(ctx context.Context, p iam.Principal, groupChatID string) ([]workspaceagent.GroupMemory, error) {
	items, err := a.inner.Memories(ctx, p, groupChatID)
	if err != nil {
		return nil, err
	}
	out := make([]workspaceagent.GroupMemory, 0, len(items))
	for _, item := range items {
		out = append(out, toWorkspaceGroupMemory(item))
	}
	return out, nil
}

func (a groupMemoryServiceAdapter) Remember(ctx context.Context, p iam.Principal, req workspaceagent.GroupRememberRequest) (workspaceagent.GroupMemory, error) {
	saved, err := a.inner.Remember(ctx, p, groupchat.RememberRequest{
		GroupChatID:      req.GroupChatID,
		ID:               req.ID,
		Title:            req.Title,
		Body:             req.Body,
		ExpectedRevision: req.ExpectedRevision,
		IdempotencyKey:   req.IdempotencyKey,
		Source: groupchat.MemorySource{
			MessageID: req.Source.MessageID,
			TopicID:   req.Source.TopicID,
			Revision:  req.Source.Revision,
			Seq:       req.Source.Seq,
			Digest:    req.Source.Digest,
		},
	})
	if err != nil {
		return workspaceagent.GroupMemory{}, err
	}
	return toWorkspaceGroupMemory(saved), nil
}

func toWorkspaceGroupMemory(item groupchat.Memory) workspaceagent.GroupMemory {
	return workspaceagent.GroupMemory{
		ID:          item.ID,
		GroupChatID: item.GroupChatID,
		Title:       item.Title,
		Body:        item.Body,
		Revision:    item.Revision,
		UpdatedAt:   item.UpdatedAt,
		Source: workspaceagent.GroupMemorySource{
			MessageID: item.Source.MessageID,
			TopicID:   item.Source.TopicID,
			Revision:  item.Source.Revision,
			Seq:       item.Source.Seq,
			Digest:    item.Source.Digest,
		},
	}
}
