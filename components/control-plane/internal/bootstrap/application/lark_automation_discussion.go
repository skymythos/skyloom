package application

import (
	"context"
	"encoding/json"
	"fmt"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"strings"
)

// collectAutomation 仅记录当前消息，不触发群 Root Agent；根命令与后续回复共享一个话题。
func (b *groupChatIM) collectAutomation(ctx context.Context, c larkChannelBootstrap, event conversation.InboundEvent) error {
	if b == nil || b.groups == nil {
		return groups.ErrWaitingContext
	}
	policy, ok := b.allowlist.(groupCollectionPolicy)
	if !ok {
		return groups.ErrForbidden
	}
	allowed, err := policy.CollectionAllowed(ctx, c.OrganizationID, c.Provider, event.ExternalChatID)
	if err != nil {
		return err
	}
	if !allowed {
		return groups.ErrForbidden
	}
	root := event.ExternalThreadID
	if root == "" {
		root = event.ExternalMessageID
	}
	_, err = b.groups.Collect(ctx, groups.CollectRequest{UnsupportedContent: event.UnsupportedContent, Channel: groups.Channel{NamespaceID: groups.ChannelNamespace(c.Provider, c.OrganizationID, c.TenantID), Provider: c.Provider, InstallationID: b.installation(c), ExternalGroupID: event.ExternalChatID, ChatName: event.ExternalChatName}, Author: groupExternalAuthor(c, event), ExternalMessageID: event.ExternalMessageID, ExternalThreadID: root, Text: event.Text})
	return err
}

func (b *larkPlatformBackend) automationDiscussion(ctx context.Context, p iam.Principal, workspace string, origin *automation.MessageOrigin) (string, string, error) {
	if origin == nil || !origin.Group {
		return "", "", nil
	}
	if b.GroupChats == nil {
		return "", "", groups.ErrWaitingContext
	}
	if err := b.authorizeAutomationDiscussion(ctx, origin); err != nil {
		return "", "", err
	}
	c := b.External.config

	service := b.GroupChats.groups
	group, err := service.EnsureVerifiedChannel(ctx, p, b.GroupChats.collectionChannel(c, origin.ChatID), workspace)
	if err != nil {
		return "", "", err
	}
	topic, err := service.EnsureTopic(ctx, p, group.ID, origin.RootMessageID)
	if err != nil {
		return "", "", err
	}
	snap, err := service.Context(ctx, p, groups.ReadRequest{GroupChatID: group.ID, TopicID: topic.ID, DiscussionOnly: true, CutoffMessageID: origin.MessageID})
	if err != nil {
		return "", "", err
	}
	text, digest, err := discussionText(snap)
	if err != nil {
		return "", "", err
	}
	origin.Context = &automation.DiscussionContext{GroupID: group.ID, TopicID: topic.ID, SnapshotID: snap.SnapshotID, Digest: snap.Digest}
	return b.automationRootContext(ctx, p, origin, snap, text, digest)
}

func (b *larkPlatformBackend) automationRootContext(ctx context.Context, p iam.Principal, origin *automation.MessageOrigin, snap gc.Snapshot, text, digest string) (string, string, error) {
	service := b.GroupChats.groups
	groupID := origin.Context.GroupID
	root, parent, err := service.ExternalMessage(ctx, p, groupID, origin.RootMessageID)
	if err != nil {
		return "", "", err
	}
	if root.UnsupportedContent || len(root.Attachments) > 0 {
		return "", "", groups.ErrWaitingContext
	}
	origin.Context.Root = &gc.MessageReference{MessageID: root.MessageID, Revision: root.Revision, Seq: root.Seq, Digest: root.Digest}
	origin.Context.RootTopicID = parent
	rootText := automationRootText(root.Text)
	included := false
	for _, message := range snap.Messages {
		included = included || message.MessageID == root.MessageID
	}
	if !included && !root.Deleted && rootText != "" {
		text = "原始需求：" + rootText + "\n" + text
	}
	ref, _ := json.Marshal(origin.Context.Root)
	digest = gc.Digest([]byte(digest + string(ref)))
	return text, digest, nil
}

func discussionText(snap gc.Snapshot) (string, string, error) {
	var lines []string
	for _, event := range snap.Messages {
		if event.Deleted {
			continue
		}
		if event.UnsupportedContent || len(event.Attachments) > 0 {
			return "", "", groups.ErrWaitingContext
		}
		lines = append(lines, fmt.Sprintf("%s: %s", event.AuthorLabel(), event.Text))
	}
	raw, _ := json.Marshal(snap.Messages)
	text := strings.Join(lines, "\n")
	if len(text) > 64<<10 {
		return "", "", groups.ErrWaitingContext
	}
	return text, gc.Digest(raw), nil
}

func automationText(session bot.Session, origin *automation.MessageOrigin, text string) bot.Result {
	result := bot.Result{Session: session, Text: text, PlainText: true}
	if origin != nil {
		result.ReplyTo, result.Threaded = origin.RootMessageID, true
	}
	return result
}

func (b *larkPlatformBackend) authorizeAutomationDiscussion(ctx context.Context, origin *automation.MessageOrigin) error {
	c := b.External.config
	if origin.ConnectionID != c.ConnectionID || origin.AppID != c.AppID || origin.TenantID != c.TenantID || origin.Provider != c.Provider {
		return groups.ErrForbidden
	}
	policy, ok := b.GroupChats.allowlist.(groupCollectionPolicy)
	if !ok {
		return groups.ErrForbidden
	}
	allowed, err := policy.CollectionAllowed(ctx, c.OrganizationID, c.Provider, origin.ChatID)
	if err != nil {
		return err
	}
	if !allowed {
		return groups.ErrForbidden
	}
	return nil
}

func automationRootText(text string) string {
	parsed, err := bot.Parse(text)
	if err != nil || parsed.Command != "automation" {
		return text
	}
	return parsed.Text
}
