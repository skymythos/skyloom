package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const aiCardTemplateID = "382e4302-551d-4880-bf29-a30acfab2e71.schema"

func (a *Adapter) sendAssistantReply(ctx context.Context, reply imgateway.Reply) error {
	if err := validateAssistantReply(reply); err != nil {
		return err
	}
	view := reply.View.Assistant
	md := boundedDingTalkMarkdown(reply)
	prev, err := loadAssistantCheckpoint(reply)
	if err != nil {
		return err
	}
	if prev.AssistantVersion == view.Version && prev.AssistantState == view.State && !prev.Pending {
		if prev.OutTrackID != "" {
			reply.ExternalMessageID = prev.OutTrackID
		}
		return nil
	}
	if prev.FallbackMarkdown {
		return a.deliverAssistantMarkdownFallback(ctx, reply, prev, md)
	}
	if !prev.CardCreated {
		return a.createAssistantCardOrFallback(ctx, reply, md)
	}
	return a.streamUpdateAssistantCard(ctx, reply, prev, md)
}

func validateAssistantReply(reply imgateway.Reply) error {
	if reply.ID == "" || reply.ChatID == "" || reply.View == nil || reply.View.Assistant == nil || reply.View.Assistant.Version == 0 {
		return imgateway.ErrInvalid
	}
	if reply.ChatType != imgateway.ChatTypeGroup && reply.ChatType != imgateway.ChatTypeDirect {
		return imgateway.ErrInvalid
	}
	return nil
}

func boundedDingTalkMarkdown(reply imgateway.Reply) string {
	md := renderAssistantMarkdown(reply)
	if utf8.RuneCountInString(md) > maxReplyRunes {
		return truncateUTF8Runes(md, maxReplyRunes)
	}
	return md
}

func loadAssistantCheckpoint(reply imgateway.Reply) (delivery, error) {
	var prev delivery
	if len(reply.Delivery) == 0 {
		return prev, nil
	}
	if json.Unmarshal(reply.Delivery, &prev) != nil || prev.ReplyID != reply.ID || prev.Chat != reply.ChatID {
		return prev, imgateway.ErrInvalid
	}
	return prev, nil
}

func (a *Adapter) createAssistantCardOrFallback(ctx context.Context, reply imgateway.Reply, md string) error {
	view := reply.View.Assistant
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return err
	}
	outTrackID := "skycard_" + sanitizeTrackID(reply.ID)
	payload := a.buildCreateCardPayload(reply, outTrackID, md)
	var out struct {
		Success bool `json:"success"`
	}
	createErr := a.post(ctx, "/v1.0/card/instances/createAndDeliver", token, payload, &out)
	if createErr != nil {
		// 应用未开通 Card.Instance.Write 或接口拒绝时自动降级到普通 Markdown 消息。
		cp := delivery{
			ReplyID:          reply.ID,
			Chat:             reply.ChatID,
			ChatType:         reply.ChatType,
			Revision:         reply.Revision,
			FallbackMarkdown: true,
			AssistantVersion: view.Version,
			AssistantState:   view.State,
		}
		return a.deliverAssistantMarkdownFallback(ctx, reply, cp, md)
	}
	cp := delivery{
		ReplyID:          reply.ID,
		Chat:             reply.ChatID,
		ChatType:         reply.ChatType,
		OutTrackID:       outTrackID,
		CardCreated:      true,
		AssistantVersion: view.Version,
		AssistantState:   view.State,
		Revision:         reply.Revision,
	}
	reply.ExternalMessageID = outTrackID
	return a.saveDelivery(ctx, reply, cp)
}

func (a *Adapter) buildCardPayload(reply imgateway.Reply, outTrackID, flowStatus, md string) map[string]any {
	payload := map[string]any{
		"cardTemplateId": aiCardTemplateID,
		"outTrackId":     outTrackID,
		"callbackType":   "STREAM",
		"cardData":       map[string]any{"cardParamMap": map[string]string{"flowStatus": flowStatus, "content": md, "msgContent": md}},
	}
	if reply.ChatType == imgateway.ChatTypeGroup {
		payload["openSpaceId"] = "dtv1.card//IM_GROUP." + reply.ChatID
		payload["imGroupOpenSpaceModel"] = map[string]any{"supportForward": true}
		payload["imGroupOpenDeliverModel"] = map[string]any{"robotCode": a.cfg.RobotCode}
	} else {
		payload["openSpaceId"] = "dtv1.card//IM_ROBOT." + reply.ChatID
		payload["imRobotOpenSpaceModel"] = map[string]any{"supportForward": true}
		payload["imRobotOpenDeliverModel"] = map[string]any{"spaceType": "IM_ROBOT"}
	}
	return payload
}

func (a *Adapter) buildCreateCardPayload(reply imgateway.Reply, outTrackID, md string) map[string]any {
	return a.buildCardPayload(reply, outTrackID, dingTalkFlowStatus(reply.Streaming, reply.View.Assistant.State), md)
}

func (a *Adapter) streamUpdateAssistantCard(ctx context.Context, reply imgateway.Reply, prev delivery, md string) error {
	view := reply.View.Assistant
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return err
	}
	body := map[string]any{
		"outTrackId": prev.OutTrackID,
		"guid":       fmt.Sprintf("%s_%d", prev.OutTrackID, view.Version),
		"key":        "content",
		"content":    md,
		"isFull":     true,
		"isFinalize": !reply.Streaming,
	}
	if err := a.requestJSON(ctx, http.MethodPut, a.apiBaseURL()+"/v1.0/card/streaming", token, body, nil); err != nil {
		if !reply.Streaming {
			return a.deliverAssistantMarkdownFallback(ctx, reply, prev, md)
		}
		return err
	}
	prev.Revision = reply.Revision
	prev.AssistantVersion = view.Version
	prev.AssistantState = view.State
	reply.ExternalMessageID = prev.OutTrackID
	return a.saveDelivery(ctx, reply, prev)
}

func (a *Adapter) deliverAssistantMarkdownFallback(ctx context.Context, reply imgateway.Reply, cp delivery, md string) error {
	view := reply.View.Assistant
	cp.FallbackMarkdown = true
	cp.Revision = reply.Revision
	cp.AssistantVersion = view.Version
	cp.AssistantState = view.State
	// 流式中间帧静默记录检查点，避免在降级模式下刷屏。
	if reply.Streaming {
		return a.saveDelivery(ctx, reply, cp)
	}
	fallbackReply := reply
	fallbackReply.PlainText = false
	fallbackReply.Streaming = false
	fallbackReply.View = nil
	receipt, err := a.sendMessage(ctx, fallbackReply, md)
	if err != nil {
		return err
	}
	cp.ProcessKey = receipt
	cp.Pending = false
	reply.DeliveryReceiptID = receipt
	return a.saveDelivery(ctx, reply, cp)
}

func (a *Adapter) fetchAccessToken(ctx context.Context) (string, error) {
	var access struct {
		Token string `json:"accessToken"`
	}
	if err := a.post(ctx, "/v1.0/oauth2/accessToken", "", map[string]string{"appKey": a.cfg.AppID, "appSecret": a.cfg.AppSecret}, &access); err != nil {
		return "", err
	}
	if access.Token == "" {
		return "", imgateway.ErrUnavailable
	}
	return access.Token, nil
}

func dingTalkFlowStatus(streaming bool, state string) string {
	if streaming || state == "running" || state == "executing" || state == "reporting" {
		return "1"
	}
	if state == "failed" || state == "cancelled" || state == "unknown" {
		return "5"
	}
	return "3"
}

func renderAssistantMarkdown(reply imgateway.Reply) string {
	view := reply.View.Assistant
	text := strings.TrimSpace(reply.Text)
	if text == "" {
		text = "正在思考…"
	}
	var b strings.Builder
	b.WriteString(text)
	if !reply.Streaming && view.State == "confirmation_required" && view.Confirmation != nil {
		b.WriteString("\n\n---\n**需要你的确认**\n")
		b.WriteString(strings.TrimSpace(view.Confirmation.Summary))
		b.WriteString("\n\n请点击卡片按钮或直接回复「同意」/「拒绝」。")
	}
	if summary := formatAssistantMetaLine(view); summary != "" {
		b.WriteString("\n\n> ")
		b.WriteString(summary)
	}
	return b.String()
}

func formatAssistantMetaLine(view *imgateway.AssistantTurnView) string {
	parts := []string{dingTalkStateLabel(view.State)}
	ins := view.Insights
	if ins == nil {
		return strings.Join(parts, " · ")
	}
	if m := strings.TrimSpace(ins.Model); m != "" {
		parts = append(parts, m)
	}
	if ins.ElapsedMillis != nil {
		parts = append(parts, fmt.Sprintf("%.2fs", float64(*ins.ElapsedMillis)/1000))
	}
	if len(ins.Activities) > 0 {
		parts = append(parts, fmt.Sprintf("工具 %d", len(ins.Activities)))
	}
	return strings.Join(parts, " · ")
}

func dingTalkStateLabel(state string) string {
	switch state {
	case "running":
		return "生成中"
	case "confirmation_required":
		return "等待确认"
	case "executing":
		return "执行中"
	case "completed":
		return "已完成"
	case "cancelled":
		return "已取消"
	case "failed":
		return "执行失败"
	case "unknown":
		return "结果待确认"
	default:
		return strings.TrimSpace(state)
	}
}

func sanitizeTrackID(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if isSafeTrackRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	if b.Len() == 0 {
		return "turn"
	}
	return b.String()
}

func isSafeTrackRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}

func truncateUTF8Runes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:max(0, maxRunes-1)]) + "…"
}

type cardCallbackPayload struct {
	OutTrackID     string `json:"outTrackId"`
	UserID         string `json:"userId"`
	CorpID         string `json:"corpId"`
	SpaceID        string `json:"spaceId"`
	Content        string `json:"content"`
	CardActionData struct {
		CardPrivateData struct {
			Params map[string]any `json:"params"`
		} `json:"cardPrivateData"`
	} `json:"cardActionData"`
}

func (a *Adapter) handleCardCallback(ctx context.Context, msg streamMessage) (string, error) {
	if a.cfg.RoleIngress.IsZero() {
		return a.handlePlatformCardCallback(ctx, msg)
	}
	if a.cfg.RoleActions == nil {
		return "", imgateway.ErrForbidden
	}
	var payload cardCallbackPayload
	if json.Unmarshal([]byte(msg.Data), &payload) != nil {
		return "", imgateway.ErrInvalid
	}
	params := extractCardCallbackParams(payload)
	action, err := decodeCardActionFromParams(params)
	if err != nil {
		return "", err
	}
	chatID := extractChatIDFromSpace(payload.SpaceID, payload.UserID)
	ev := imgateway.RoleCardActionEvent{
		Role:              a.cfg.RoleIngress,
		Provider:          "dingtalk",
		TenantID:          a.cfg.TenantID,
		ExternalChatID:    chatID,
		ExternalMessageID: strings.TrimSpace(payload.OutTrackID),
		SenderExternalID:  strings.TrimSpace(payload.UserID),
		SenderUserID:      strings.TrimSpace(payload.UserID),
		SenderTenantKey:   strings.TrimSpace(payload.CorpID),
		EventID:           strings.TrimSpace(msg.Headers.MessageID),
		Action:            action,
	}
	if !ev.Valid() {
		return "", imgateway.ErrInvalid
	}
	if err := a.cfg.RoleActions.HandleRoleCardAction(ctx, ev); err != nil {
		if rej, ok := errors.AsType[*imgateway.ActionRejection](err); ok {
			return marshalCallbackToast(rej.Message), nil
		}
		return "", err
	}
	return marshalCallbackToast("操作已受理，正在处理。"), nil
}

func extractCardCallbackParams(payload cardCallbackPayload) map[string]any {
	if len(payload.CardActionData.CardPrivateData.Params) > 0 {
		return payload.CardActionData.CardPrivateData.Params
	}
	if strings.TrimSpace(payload.Content) == "" {
		return nil
	}
	var nested struct {
		CardPrivateData struct {
			Params map[string]any `json:"params"`
		} `json:"cardPrivateData"`
	}
	if json.Unmarshal([]byte(payload.Content), &nested) != nil {
		return nil
	}
	return nested.CardPrivateData.Params
}

func decodeCardActionFromParams(params map[string]any) (imgateway.CardAction, error) {
	if len(params) == 0 {
		return imgateway.CardAction{}, imgateway.ErrInvalid
	}
	if rawAction, ok := params["fusion_action"].(string); ok && strings.TrimSpace(rawAction) != "" {
		var a imgateway.CardAction
		if json.Unmarshal([]byte(rawAction), &a) == nil {
			return a, nil
		}
		return imgateway.CardAction{}, imgateway.ErrInvalid
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return imgateway.CardAction{}, imgateway.ErrInvalid
	}
	var a imgateway.CardAction
	if json.Unmarshal(raw, &a) != nil {
		return imgateway.CardAction{}, imgateway.ErrInvalid
	}
	return a, nil
}

func extractChatIDFromSpace(spaceID, userID string) string {
	trimmed := strings.TrimSpace(spaceID)
	if cid, ok := strings.CutPrefix(trimmed, "dtv1.card//IM_GROUP."); ok && cid != "" {
		return cid
	}
	if uid, ok := strings.CutPrefix(trimmed, "dtv1.card//IM_ROBOT."); ok && uid != "" {
		return uid
	}
	return strings.TrimSpace(userID)
}

func marshalCallbackToast(msg string) string {
	raw, _ := json.Marshal(map[string]any{"toast": map[string]string{"content": msg}})
	return string(raw)
}

var dingTalkProposalStates = map[string][2]string{
	"":          {"待确认", "1"},
	"pending":   {"待确认", "1"},
	"confirmed": {"已确认", "3"},
	"rejected":  {"已拒绝", "5"},
	"expired":   {"已过期", "5"},
}

func isValidProposalTarget(reply imgateway.Reply) bool {
	if reply.ScheduleProposal == nil || reply.Streaming || reply.Threaded || reply.Setup != nil || reply.Interaction != nil || reply.View != nil {
		return false
	}
	return reply.ChatType == imgateway.ChatTypeGroup || reply.ChatType == imgateway.ChatTypeDirect
}

func (a *Adapter) validateDingTalkProposal(reply imgateway.Reply) (string, string, error) {
	if !isValidProposalTarget(reply) || strings.TrimSpace(reply.ScheduleProposal.ProposalID) == "" || strings.TrimSpace(reply.Text) == "" {
		return "", "", imgateway.ErrInvalid
	}
	if !a.cfg.RoleIngress.IsZero() && a.cfg.RoleActions == nil {
		return "", "", imgateway.ErrForbidden
	}
	meta, ok := dingTalkProposalStates[strings.TrimSpace(reply.ScheduleProposal.State)]
	if !ok {
		return "", "", imgateway.ErrInvalid
	}
	title := strings.TrimSpace(reply.ScheduleProposal.Title)
	if title == "" {
		title = "群定时任务变更提案"
	}
	return "### " + title + " · " + meta[0] + "\n\n" + strings.TrimSpace(reply.Text), meta[1], nil
}

func (a *Adapter) sendScheduleProposalReply(ctx context.Context, reply imgateway.Reply) error {
	md, flowStatus, err := a.validateDingTalkProposal(reply)
	if err != nil {
		return err
	}
	prev, err := loadAssistantCheckpoint(reply)
	if err != nil {
		return err
	}
	if prev.Revision == reply.Revision && !prev.Pending && (prev.CardCreated || prev.ProcessKey != "") {
		reply.ExternalMessageID = prev.OutTrackID
		if reply.ExternalMessageID == "" {
			reply.DeliveryReceiptID, reply.ExternalMessageID = prev.ProcessKey, prev.ProcessKey
		}
		return nil
	}
	if prev.CardCreated && prev.OutTrackID != "" {
		return a.updateDingTalkProposalCard(ctx, reply, prev, md)
	}
	return a.createDingTalkProposalCardOrFallback(ctx, reply, flowStatus, md)
}

func (a *Adapter) createDingTalkProposalCardOrFallback(ctx context.Context, reply imgateway.Reply, flowStatus, md string) error {
	if token, err := a.fetchAccessToken(ctx); err == nil {
		outTrackID := "skyprop_" + sanitizeTrackID(reply.ID)
		var out struct {
			Success bool `json:"success"`
		}
		if a.post(ctx, "/v1.0/card/instances/createAndDeliver", token, a.buildCardPayload(reply, outTrackID, flowStatus, md), &out) == nil {
			reply.ExternalMessageID = outTrackID
			return a.saveDelivery(ctx, reply, delivery{ReplyID: reply.ID, Chat: reply.ChatID, ChatType: reply.ChatType, OutTrackID: outTrackID, CardCreated: true, Revision: reply.Revision})
		}
	}
	receipt, sendErr := a.sendMessage(ctx, reply, md)
	if sendErr != nil {
		return sendErr
	}
	reply.DeliveryReceiptID, reply.ExternalMessageID = receipt, receipt
	return a.saveDelivery(ctx, reply, delivery{ReplyID: reply.ID, Chat: reply.ChatID, ChatType: reply.ChatType, ProcessKey: receipt, FallbackMarkdown: true, Revision: reply.Revision})
}

func (a *Adapter) updateDingTalkProposalCard(ctx context.Context, reply imgateway.Reply, prev delivery, md string) error {
	token, err := a.fetchAccessToken(ctx)
	if err != nil {
		return err
	}
	body := map[string]any{"outTrackId": prev.OutTrackID, "guid": fmt.Sprintf("%s_%d", prev.OutTrackID, reply.Revision), "key": "content", "content": md, "isFull": true, "isFinalize": true}
	if err := a.requestJSON(ctx, http.MethodPut, a.apiBaseURL()+"/v1.0/card/streaming", token, body, nil); err != nil {
		return err
	}
	prev.Revision, reply.ExternalMessageID = reply.Revision, prev.OutTrackID
	return a.saveDelivery(ctx, reply, prev)
}
