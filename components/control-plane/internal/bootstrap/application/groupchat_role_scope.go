package application

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

type sharedGroupReader interface {
	Get(context.Context, iam.Principal, string) (groupchat.Group, error)
	GetTopic(context.Context, iam.Principal, string, string) (groupchat.Group, error)
}

// 群受众来自已准入 Turn 的冻结来源，不能从路由参数或显示标题猜测。
// 当前授权每次重新查询；混合私聊历史不能成为共享角色的记忆范围。
func currentConversationGroup(ctx context.Context, p iam.Principal, groups sharedGroupReader, detail chat.ConversationDetail) (string, bool, error) {
	id, topic := "", ""
	for _, turn := range detail.Turns {
		if turn.Instructions == nil {
			continue
		}
		for _, entry := range turn.Instructions.Sources {
			if entry.Kind != "group_context_binding" || !entry.Enabled {
				continue
			}
			if entry.ID == "" || entry.Version == "" || id != "" && (id != entry.ID || topic != entry.Version) {
				return "", true, groupchat.ErrForbidden
			}
			id, topic = entry.ID, entry.Version
		}
	}
	if id == "" {
		return "", false, nil
	}
	if groups == nil || detail.Conversation.UserID != p.SubjectID || !p.CanAccessWorkspace(detail.Conversation.WorkspaceID) || !groupExecutionConversationMatches(detail, id, topic, "", false) {
		return "", true, groupchat.ErrForbidden
	}
	group, err := groups.GetTopic(ctx, p, id, topic)
	if err != nil {
		return "", true, err
	}
	if group.ID != id || group.TopicID != topic || group.Membership.UserID != p.SubjectID || !group.Membership.Read {
		return "", true, groupchat.ErrForbidden
	}
	for _, turn := range detail.Turns {
		if !groupHistoryPermitted(turn.Instructions, group.Membership.HistoryFrom) {
			return "", true, groupchat.ErrForbidden
		}
	}
	return id, true, nil
}

// GroupChat 群角色记忆授权。
type groupRoleMemoryAccess struct {
	groups sharedGroupReader
}

func (a groupRoleMemoryAccess) AuthorizeGroupRoleMemory(ctx context.Context, p iam.Principal, action rolememory.Action, scope rolememory.Scope) error {
	if scope.Audience.Kind != rolememory.AudienceGroup || p.IsService() || p.Status != iam.UserActive || a.groups == nil {
		return rolememory.ErrForbidden
	}
	// 拒绝历史遗留的旧渠道群 ID（group-<sha256>），防止误落入新 GroupChat 查询。
	if strings.HasPrefix(scope.Audience.ID, "group-") && len(scope.Audience.ID) == 70 {
		if _, err := hex.DecodeString(scope.Audience.ID[6:]); err == nil {
			return rolememory.ErrForbidden
		}
	}
	group, err := a.groups.Get(ctx, p, scope.Audience.ID)
	if errors.Is(err, groupchat.ErrForbidden) || errors.Is(err, groupchat.ErrNotFound) {
		return rolememory.ErrForbidden
	}
	if err != nil {
		return err
	}
	if group.ID != scope.Audience.ID || group.Membership.UserID != p.SubjectID || !group.Membership.Read || scope.WorkspaceID != "" && !p.CanAccessWorkspace(scope.WorkspaceID) {
		return rolememory.ErrForbidden
	}
	if action != rolememory.ActionRead && !group.Membership.Write {
		return rolememory.ErrForbidden
	}
	return nil
}

func mapGroupRoleError(err error) error {
	if errors.Is(err, groupchat.ErrForbidden) || errors.Is(err, groupchat.ErrNotFound) || errors.Is(err, groupchat.ErrInvalid) {
		return collaboration.ErrForbidden
	}
	return err
}

func mapGroupAuthorityError(err error) error {
	if errors.Is(err, groupchat.ErrForbidden) || errors.Is(err, groupchat.ErrNotFound) || errors.Is(err, groupchat.ErrInvalid) {
		return collaborationrun.ErrForbidden
	}
	return collaborationrun.ErrAuthorityDependency
}

func frozenSharedGroupProof(snapshot *chat.InstructionSnapshot, groupID string) (*collaborationrun.SharedGroupProof, error) {
	if snapshot == nil {
		return nil, collaborationrun.ErrRootAuthorityRejected
	}
	var binding *chat.InstructionSource
	for i := range snapshot.Sources {
		entry := &snapshot.Sources[i]
		if entry.Enabled && entry.Kind == "group_context_binding" && entry.ID == groupID {
			binding = entry
		}
	}
	if binding == nil {
		return nil, collaborationrun.ErrRootAuthorityRejected
	}
	for _, entry := range snapshot.Sources {
		if entry.Enabled && entry.Kind == "group_context" && entry.ID == binding.Content && entry.Digest == binding.Digest {
			cutoff, err := strconv.ParseInt(entry.Version, 10, 64)
			if err != nil || cutoff < 1 {
				return nil, collaborationrun.ErrRootAuthorityRejected
			}
			return &collaborationrun.SharedGroupProof{Verified: true, MemberVerified: true, GroupChatID: groupID, TopicID: binding.Version, SnapshotID: binding.Content, SnapshotDigest: binding.Digest, CutoffSeq: cutoff}, nil
		}
	}
	return nil, collaborationrun.ErrRootAuthorityRejected
}
