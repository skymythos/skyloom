package slack

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (a *Adapter) normalizeEvent(ev envelope) (imgateway.InboundEvent, bool, int) {
	e := ev.Event
	fileShare := e.Type == "message" && e.Subtype == "file_share"
	if a.isIgnoredSlackEvent(ev, fileShare) {
		return imgateway.InboundEvent{}, false, http.StatusOK
	}
	kind, ok := classifySlackChatType(e.Type, e.ChannelType)
	if !ok {
		return imgateway.InboundEvent{}, false, http.StatusOK
	}
	attachments := ev.messageAttachments()
	if fileShare && len(attachments) == 0 {
		return imgateway.InboundEvent{}, false, http.StatusOK
	}
	thread := e.Thread
	if thread == "" {
		thread = e.TS
	}
	botID := a.effectiveBotUserID()
	text, mentions, mentioned := parseSlackMentions(e.Text, botID)
	role := a.cfg.RoleIngress
	// 供应商私有下载 URL 不进入持久化载荷；资源只能由文件 ID 定位。
	payload, _ := json.Marshal(ev)
	in := imgateway.InboundEvent{Provider: "slack", TenantID: ev.Team, ExternalChatID: e.Channel, EventID: ev.EventID, ExternalMessageID: e.TS, ExternalThreadID: thread, ReplyInThread: e.Thread != "" && e.Thread != e.TS, SenderExternalID: e.User, SenderUserID: e.User, SenderKind: imgateway.SenderKindUser, ChatType: kind, GroupCoverage: imgateway.CoverageSubscribedMessages, Text: text, RawText: e.Text, MentionedBot: mentioned, Mentions: mentions, Attachments: attachments, UnsupportedContent: len(attachments) > 0 && text == "", Payload: payload, OccurredAt: a.now(), ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ReceiverExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if !in.Valid() {
		return imgateway.InboundEvent{}, false, http.StatusBadRequest
	}
	return in, true, http.StatusOK
}

// isIgnoredSlackEvent 过滤 edited/deleted/bot/system 等事件，避免生成重复或非人类任务。
func (a *Adapter) isIgnoredSlackEvent(ev envelope, fileShare bool) bool {
	e := ev.Event
	if e.Type != "message" && e.Type != "app_mention" {
		return true
	}
	if e.Subtype != "" && !fileShare {
		return true
	}
	return e.Bot != "" || e.App != "" || len(e.Edited) > 0 || e.User == "" || e.User == a.effectiveBotUserID()
}

func classifySlackChatType(eventType, channelType string) (imgateway.ChatType, bool) {
	if channelType == "im" {
		return imgateway.ChatTypeDirect, true
	}
	if eventType == "app_mention" || channelType == "channel" || channelType == "group" || channelType == "mpim" {
		return imgateway.ChatTypeGroup, true
	}
	return "", false
}

func parseSlackMentions(raw, botID string) (string, []imgateway.Mention, bool) {
	text := raw
	mentions := []imgateway.Mention{}
	for rest := text; ; {
		i := strings.Index(rest, "<@")
		if i < 0 {
			break
		}
		rest = rest[i+2:]
		j := strings.IndexByte(rest, '>')
		if j < 0 {
			break
		}
		id, _, _ := strings.Cut(rest[:j], "|")
		if id != "" {
			mentions = append(mentions, imgateway.Mention{Key: "<@" + rest[:j] + ">", ExternalID: id, IsBot: id == botID})
		}
		rest = rest[j+1:]
	}
	mentioned := false
	for _, m := range mentions {
		if m.IsBot {
			mentioned = true
			text = strings.ReplaceAll(text, m.Key, "")
		}
	}
	return strings.TrimSpace(text), mentions, mentioned
}

// messageAttachments 为共享群生成稳定的材料 ID，同时保留文件 API 所需的原始 ID。
// 同一消息重投得到相同 ID。F1 在另一个频道或消息被转发时，保持独立的来源定位。
func (ev envelope) messageAttachments() []groupcontext.Attachment {
	var attachments []groupcontext.Attachment
	seen := map[string]bool{}
	for _, file := range ev.Event.Files {
		if !validSlackID(file.ID) || !strings.HasPrefix(file.ID, "F") || len(file.Name) > 1000 || seen[file.ID] {
			continue
		}
		id := groupcontext.Digest([]byte(strings.Join([]string{"slack", ev.Team, ev.Event.Channel, ev.Event.TS, file.ID}, "\x00")))
		kind := "file"
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(file.Mimetype)), "image/") {
			kind = "image"
		}
		attachments = append(attachments, groupcontext.Attachment{ID: id, MessageID: ev.Event.TS, ResourceKey: file.ID, Name: file.Name, Kind: kind})
		seen[file.ID] = true
	}
	return attachments
}
