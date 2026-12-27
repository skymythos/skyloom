package skybot

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	dingtalkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/dingtalk"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	slackplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
	wecomplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/wecom"
)

const (
	scheduleCardSummaryLimit = 4096
	scheduleCardByteLimit    = 24 * 1024
)

var scheduleCardMentionTagStart = regexp.MustCompile(`(?i)<(\s*/?\s*at)([\s/>])`)

type scheduleCardSendFunc func(ctx context.Context, domain, appID, appSecret, openID, cardJSON, uuid string) error

type scheduleDeliveryTarget struct {
	config imgateway.ChannelConfig
	openID string
}

type larkScheduleRunNotifier struct {
	source      imgateway.ConfigSource
	identity    *iam.Service
	consoleBase func(context.Context) (string, error)
	sendCard    scheduleCardSendFunc
}

type larkCardDocument struct {
	Schema string         `json:"schema"`
	Config larkCardConfig `json:"config"`
	Header larkCardHeader `json:"header"`
	Body   larkCardBody   `json:"body"`
}

type larkCardConfig struct {
	UpdateMulti bool            `json:"update_multi"`
	Summary     larkCardContent `json:"summary"`
}

type larkCardContent struct {
	Content string `json:"content"`
}

type larkCardHeader struct {
	Template string          `json:"template"`
	Title    larkCardTagText `json:"title"`
	Subtitle larkCardTagText `json:"subtitle"`
}

type larkCardTagText struct {
	Tag     string `json:"tag"`
	Content string `json:"content"`
}

type larkCardBody struct {
	Elements []any `json:"elements"`
}

type larkCardMarkdownElement struct {
	Tag     string `json:"tag"`
	Content string `json:"content"`
}

type larkCardColumnSet struct {
	Tag      string           `json:"tag"`
	FlexMode string           `json:"flex_mode"`
	Columns  []larkCardColumn `json:"columns"`
}

type larkCardColumn struct {
	Tag      string           `json:"tag"`
	Width    string           `json:"width"`
	Elements []larkCardButton `json:"elements"`
}

type larkCardButton struct {
	Tag       string                `json:"tag"`
	Type      string                `json:"type"`
	Text      larkCardTagText       `json:"text"`
	Behaviors []larkCardURLBehavior `json:"behaviors"`
}

type larkCardURLBehavior struct {
	Type       string `json:"type"`
	DefaultURL string `json:"default_url"`
}

// BindScheduleRunNotifier 为支持主动推送钩子的定时任务存储绑定平台飞书 Bot 私聊发送器。
func BindScheduleRunNotifier(store workspaceagent.SkybotScheduleStore, source imgateway.ConfigSource, identity *iam.Service, consoleBase func(context.Context) (string, error)) error {
	if store == nil || source == nil || identity == nil {
		return nil
	}
	setter, ok := store.(interface {
		SetRunNotifier(workspaceagent.SkybotScheduleRunNotifier) error
	})
	if !ok {
		return nil
	}
	return setter.SetRunNotifier(&larkScheduleRunNotifier{
		source:      source,
		identity:    identity,
		consoleBase: consoleBase,
		sendCard:    larkplugin.SendDirectCardByOpenID,
	})
}

func (n *larkScheduleRunNotifier) NotifyScheduleRun(ctx context.Context, notification workspaceagent.SkybotScheduleRunNotification) error {
	if !n.readyToNotify(notification.Run) {
		return nil
	}
	target, ok, err := n.resolveDeliveryTarget(ctx, notification.Run)
	if err != nil || !ok {
		return err
	}
	schedulesURL, chatURL := n.buildLinks(ctx, notification.Schedule, notification.Run)
	if !imgateway.IsLarkProvider(target.config.Provider) {
		return sendNonLarkScheduleNotification(ctx, target, notification.Schedule, notification.Run, schedulesURL, chatURL)
	}
	cardJSON, err := renderScheduleRunNotificationCard(notification.Schedule, notification.Run, schedulesURL, chatURL)
	if err != nil {
		return err
	}
	return n.sendCard(ctx, target.config.Domain, target.config.AppID, target.config.AppSecret, target.openID, cardJSON, imgateway.MessageUUID("skybot-schedule-run:"+notification.Run.ID))
}

func (n *larkScheduleRunNotifier) readyToNotify(run workspaceagent.SkybotScheduleRun) bool {
	if n == nil || n.source == nil || n.identity == nil || n.sendCard == nil {
		return false
	}
	return workspaceagent.ShouldNotifyScheduleRun(run) && strings.TrimSpace(run.ID) != "" && strings.TrimSpace(run.UserID) != ""
}

func (n *larkScheduleRunNotifier) resolveDeliveryTarget(ctx context.Context, run workspaceagent.SkybotScheduleRun) (scheduleDeliveryTarget, bool, error) {
	c, err := n.source.ResolveChannel(ctx)
	if err != nil {
		return scheduleDeliveryTarget{}, false, err
	}
	if !channelCredentialsReady(c) || !n.principalCanAccessWorkspace(ctx, run.UserID, run.WorkspaceID) {
		return scheduleDeliveryTarget{}, false, nil
	}
	openID, ok, err := n.resolveLinkedOpenID(ctx, c, run.UserID)
	if err != nil || !ok {
		return scheduleDeliveryTarget{}, false, err
	}
	return scheduleDeliveryTarget{config: c, openID: openID}, true, nil
}

func channelCredentialsReady(c imgateway.ChannelConfig) bool {
	if !c.Enabled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(c.Provider)) {
	case "slack":
		return strings.TrimSpace(c.BotToken) != ""
	case "wecom":
		return strings.TrimSpace(c.AppID) != "" && strings.TrimSpace(c.AppSecret) != ""
	default:
		return strings.TrimSpace(c.AppID) != "" && strings.TrimSpace(c.AppSecret) != ""
	}
}

func sendNonLarkScheduleNotification(ctx context.Context, target scheduleDeliveryTarget, sched workspaceagent.SkybotSchedule, run workspaceagent.SkybotScheduleRun, schedulesURL, chatURL string) error {
	schedName := firstNonEmptyTrimmed(sched.Name, run.InboxTitle, "定时任务")
	_, title, subtitle := scheduleCardHeaderMeta(schedName, run)
	detail := scheduleCardDetailText(run, scheduleCardSummaryLimit)
	lines := []string{"**" + title + "** (" + subtitle + ")", detail}
	if schedulesURL != "" {
		lines = append(lines, "查看定时任务: "+schedulesURL)
	}
	if chatURL != "" {
		lines = append(lines, "查看执行会话: "+chatURL)
	}
	text := strings.Join(lines, "\n\n")
	switch strings.ToLower(strings.TrimSpace(target.config.Provider)) {
	case "slack":
		return slackplugin.SendDirectTextByUserID(ctx, target.config.BotToken, target.openID, text)
	case "dingtalk":
		return dingtalkplugin.SendDirectMarkdownByUserID(ctx, target.config.AppID, target.config.AppSecret, target.config.RobotCode, target.openID, title, text)
	case "wecom":
		return wecomplugin.SendAppDirectMarkdownByUserID(ctx, target.config.TenantID, target.config.AppID, target.config.AppSecret, target.openID, text)
	default:
		return nil
	}
}

func (n *larkScheduleRunNotifier) principalCanAccessWorkspace(ctx context.Context, userID, workspaceID string) bool {
	principal, err := n.identity.ResolveActivePrincipal(ctx, userID)
	return err == nil && !principal.IsService() && principal.CanAccessWorkspace(workspaceID)
}

func (n *larkScheduleRunNotifier) resolveLinkedOpenID(ctx context.Context, c imgateway.ChannelConfig, userID string) (string, bool, error) {
	link, err := n.identity.LinkedIdentity(ctx, c.OrganizationID, c.Provider, userID)
	if errors.Is(err, iam.ErrNotFound) || errors.Is(err, iam.ErrAuthenticationFailed) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !matchesChannelLink(c, link) {
		return "", false, nil
	}
	return link.Subject, true, nil
}

func matchesChannelLink(c imgateway.ChannelConfig, link iam.IdentityLink) bool {
	return link.ConnectionID == c.OrganizationID+":"+c.Provider &&
		link.ExternalTenantID == c.TenantID &&
		link.Issuer == c.Domain &&
		strings.TrimSpace(link.Subject) != ""
}

func (n *larkScheduleRunNotifier) buildLinks(ctx context.Context, sched workspaceagent.SkybotSchedule, run workspaceagent.SkybotScheduleRun) (string, string) {
	if n.consoleBase == nil {
		return "", ""
	}
	raw, err := n.consoleBase(ctx)
	if err != nil {
		return "", ""
	}
	base, err := parseValidScheduleConsoleOrigin(raw)
	if err != nil {
		return "", ""
	}
	wsID := firstNonEmptyTrimmed(run.WorkspaceID, sched.WorkspaceID)
	schedID := firstNonEmptyTrimmed(sched.ID, run.ScheduleID)
	if wsID == "" || schedID == "" {
		return "", ""
	}
	schedulesURL := base + "/w/" + url.PathEscape(wsID) + "/skybot/schedules?schedule=" + url.QueryEscape(schedID)
	chatURL := ""
	if convID := strings.TrimSpace(run.ConversationID); convID != "" {
		chatURL = base + "/w/" + url.PathEscape(wsID) + "/chat?mode=agent&conversation=" + url.QueryEscape(convID)
	}
	return schedulesURL, chatURL
}

func parseValidScheduleConsoleOrigin(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("invalid console origin")
	}
	return parsed.String(), nil
}

func renderScheduleRunNotificationCard(sched workspaceagent.SkybotSchedule, run workspaceagent.SkybotScheduleRun, schedulesURL, chatURL string) (string, error) {
	schedName := firstNonEmptyTrimmed(sched.Name, run.InboxTitle, "定时任务")
	template, headerTitle, subtitle := scheduleCardHeaderMeta(schedName, run)
	for _, limit := range []int{scheduleCardSummaryLimit, 2048, 512, 128} {
		card := larkCardDocument{
			Schema: "2.0",
			Config: larkCardConfig{
				UpdateMulti: true,
				Summary:     larkCardContent{Content: truncateScheduleCardText(headerTitle+" · "+subtitle, 200)},
			},
			Header: larkCardHeader{
				Template: template,
				Title:    larkCardTagText{Tag: "plain_text", Content: truncateScheduleCardText(headerTitle, 120)},
				Subtitle: larkCardTagText{Tag: "plain_text", Content: subtitle},
			},
			Body: larkCardBody{Elements: scheduleCardBodyElements(sched, schedName, run, schedulesURL, chatURL, limit)},
		}
		raw, err := json.Marshal(card)
		if err != nil {
			return "", err
		}
		if len(raw) <= scheduleCardByteLimit {
			return string(raw), nil
		}
	}
	return "", errors.New("schedule notification card exceeds byte budget")
}

func scheduleCardHeaderMeta(schedName string, run workspaceagent.SkybotScheduleRun) (template, title, subtitle string) {
	if run.Status == workspaceagent.ScheduleRunFailed {
		subtitle = "执行失败"
		if run.CancelReason == schedule.CancelForDuration {
			subtitle = "执行超时已取消"
		}
		return "red", "定时任务执行失败 · " + schedName, subtitle
	}
	return "blue", "定时任务结果 · " + schedName, "有新发现"
}

func scheduleCardBodyElements(sched workspaceagent.SkybotSchedule, schedName string, run workspaceagent.SkybotScheduleRun, schedulesURL, chatURL string, summaryLimit int) []any {
	var elements []any
	if triggeredAt := formatScheduleCardTime(sched.Timezone, run.ScheduledFor, run.FinishedAt); triggeredAt != "" {
		elements = append(elements, larkCardMarkdownElement{Tag: "markdown", Content: "**触发时间**：" + sanitizeScheduleCardMarkdown(triggeredAt)})
	}
	if inboxTitle := strings.TrimSpace(run.InboxTitle); inboxTitle != "" && inboxTitle != schedName {
		elements = append(elements, larkCardMarkdownElement{Tag: "markdown", Content: "**主题**：" + sanitizeScheduleCardMarkdown(truncateScheduleCardText(inboxTitle, 160))})
	}
	if bodyText := scheduleCardDetailText(run, summaryLimit); bodyText != "" {
		label := "结果摘要"
		if run.Status == workspaceagent.ScheduleRunFailed {
			label = "失败详情"
		}
		elements = append(elements, larkCardMarkdownElement{Tag: "markdown", Content: "**" + label + "**\n" + sanitizeScheduleCardMarkdown(bodyText)})
	}
	if actions := scheduleCardActionColumns(schedulesURL, chatURL); len(actions) > 0 {
		elements = append(elements, larkCardColumnSet{Tag: "column_set", FlexMode: "none", Columns: actions})
	}
	return elements
}

func scheduleCardDetailText(run workspaceagent.SkybotScheduleRun, limit int) string {
	var text string
	if run.Status == workspaceagent.ScheduleRunFailed {
		text = classifyScheduleFailureText(firstNonEmptyTrimmed(run.InboxSummary, run.ErrorMessage), run.ErrorCode)
	} else {
		text = firstNonEmptyTrimmed(run.InboxSummary, "定时任务已完成并上报结果，请在控制台查看详情。")
	}
	return truncateScheduleCardText(text, limit)
}

type scheduleFailureRule struct {
	tokens  []string
	message string
}

var scheduleFailureRules = []scheduleFailureRule{
	{tokens: []string{"context deadline exceeded", "timeout", "timed out"}, message: "执行超时，请稍后重试或拆分任务复杂度。"},
	{tokens: []string{"502", "503", "504", "bad gateway", "service unavailable"}, message: "上游服务暂时不可用，请稍后重试。"},
	{tokens: []string{"transport_error", "dial tcp", "connection refused", "eof"}, message: "网络连接异常，请稍后重试并在控制台查看执行会话。"},
	{tokens: []string{"401", "403", "unauthorized", "forbidden"}, message: "权限或授权校验未通过，请前往控制台检查相关连接器或模型凭据。"},
	{tokens: []string{"sandbox", "runner"}, message: "云端执行环境暂不可用，请稍后重试。"},
}

func matchesAnyScheduleToken(value string, tokens []string) bool {
	for _, token := range tokens {
		if strings.Contains(value, token) {
			return true
		}
	}
	return false
}

func classifyScheduleFailureText(raw, errorCode string) string {
	trimmed := strings.TrimSpace(raw)
	combined := strings.ToLower(trimmed + " " + strings.TrimSpace(errorCode))
	for _, rule := range scheduleFailureRules {
		if matchesAnyScheduleToken(combined, rule.tokens) {
			return rule.message
		}
	}
	if trimmed != "" && containsHanRune(trimmed) && !strings.Contains(trimmed, "http://") && !strings.Contains(trimmed, "https://") {
		return trimmed
	}
	return "定时任务未成功完成，请在控制台查看执行会话。"
}

func containsHanRune(value string) bool {
	for _, r := range value {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

func scheduleCardActionColumns(schedulesURL, chatURL string) []larkCardColumn {
	var cols []larkCardColumn
	if schedulesURL != "" {
		cols = append(cols, newScheduleCardButtonColumn("primary", "查看定时任务", schedulesURL))
	}
	if chatURL != "" {
		cols = append(cols, newScheduleCardButtonColumn("default", "查看执行会话", chatURL))
	}
	return cols
}

func newScheduleCardButtonColumn(buttonType, label, targetURL string) larkCardColumn {
	return larkCardColumn{
		Tag:   "column",
		Width: "auto",
		Elements: []larkCardButton{{
			Tag:       "button",
			Type:      buttonType,
			Text:      larkCardTagText{Tag: "plain_text", Content: label},
			Behaviors: []larkCardURLBehavior{{Type: "open_url", DefaultURL: targetURL}},
		}},
	}
}

func formatScheduleCardTime(tz string, scheduledFor time.Time, finishedAt *time.Time) string {
	target := scheduledFor
	if target.IsZero() && finishedAt != nil {
		target = *finishedAt
	}
	if target.IsZero() {
		return ""
	}
	loc := time.UTC
	if trimmed := strings.TrimSpace(tz); trimmed != "" {
		if loaded, err := time.LoadLocation(trimmed); err == nil {
			loc = loaded
		}
	}
	return target.In(loc).Format("2006-01-02 15:04:05 MST")
}

func sanitizeScheduleCardMarkdown(value string) string {
	return scheduleCardMentionTagStart.ReplaceAllString(value, "&lt;$1$2")
}

func truncateScheduleCardText(value string, maxRunes int) string {
	cleaned := strings.TrimSpace(value)
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
