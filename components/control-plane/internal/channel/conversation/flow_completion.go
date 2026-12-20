package conversation

import (
	"context"
	"encoding/json"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// OutboxKindFlowCompleted 把一次编排 Run 的结果发到流程绑定的群。
const OutboxKindFlowCompleted = imgateway.OutboxKindFlowCompleted

// flowTerminalEventTypes 是带结果去向的 Run 终态事件。投影查询和 ParseFlowCompletion
// 使用同一个列表。
var flowTerminalEventTypes = []string{"cowork.run.succeeded", "cowork.run.failed", "cowork.run.canceled"}

const (
	// flowTextLimit 是消息中结论或失败原因的字符上限。
	flowTextLimit = 1000
	// flowArtifactLimit 是消息中逐行列出的产物数量上限。
	flowArtifactLimit = 10
)

// FlowArtifact 是消息中的一个产物。URI 只用来生成 Console 链接，不直接出现在消息中。
type FlowArtifact struct {
	Name string `json:"name"`
	URI  string `json:"uri"`
}

// FlowCompletion 是一次编排 Run 中成员可见的结果。去向来自 Run 冻结的
// deliverTo。会话去向放在 Locator；成员去向放在 ExternalUserID。发送前仍要复核。
type FlowCompletion struct {
	PlatformBotID       string
	Origin              *automation.MessageOrigin
	ExecutionGeneration uint64
	Locator             ChatLocator
	ExternalUserID      string
	RunID               string
	WorkspaceID         string
	FlowName            string
	Status              string
	Conclusion          string
	ConclusionTruncated bool
	ActiveMillis        *int64
	Usage               *automation.Usage
	Failure             string
	Artifacts           []FlowArtifact
	view                *imgateway.FlowCompletionView
}

// FlowCompletionSource 列出还没有发到群中的编排 Run 终态事件。
type FlowCompletionSource interface {
	ListFlowCompletions(ctx context.Context, limit int) ([]FlowCompletion, error)
}

// flowRunEvent 是本包从 Run 终态事件中读取的字段。
type flowRunEvent struct {
	WorkspaceID string `json:"workspaceId"`
	Type        string `json:"type"`
	Data        struct {
		RunID               string                    `json:"runId"`
		Origin              *automation.MessageOrigin `json:"origin"`
		ExecutionGeneration uint64                    `json:"executionGeneration"`
		DefinitionName      string                    `json:"definitionName"`
		Status              string                    `json:"status"`
		Conclusion          string                    `json:"conclusion"`
		ConclusionTruncated bool                      `json:"conclusionTruncated"`
		ActiveMillis        *int64                    `json:"activeMillis"`
		Usage               *automation.Usage         `json:"usage"`
		Failure             string                    `json:"failure"`
		DeliverTo           *struct {
			PlatformBotID  string `json:"platformBotId"`
			ExternalChatID string `json:"externalChatId"`
			ExternalUserID string `json:"externalUserId"`
		} `json:"deliverTo"`
		Outputs map[string]map[string]json.RawMessage `json:"outputs"`
	} `json:"data"`
}

// ParseFlowCompletion 解码一个 Run 终态事件。事件类型不对、没有 runId 或没有
// deliverTo 时返回 false。
func ParseFlowCompletion(raw []byte) (FlowCompletion, bool) {
	var event flowRunEvent
	if json.Unmarshal(raw, &event) != nil || !slices.Contains(flowTerminalEventTypes, event.Type) {
		return FlowCompletion{}, false
	}
	data := event.Data
	if data.Status == "" {
		data.Status = strings.TrimPrefix(event.Type, "cowork.run.")
	}
	if data.Origin != nil {
		o := data.Origin
		if data.RunID == "" || o.Provider == "" || o.TenantID == "" || o.ChatID == "" || o.RootMessageID == "" || o.MessageID == "" || data.ExecutionGeneration == 0 {
			return FlowCompletion{}, false
		}
		return FlowCompletion{Origin: o, ExecutionGeneration: data.ExecutionGeneration, Locator: ChatLocator{Provider: o.Provider, TenantID: o.TenantID, ExternalChatID: o.ChatID}, RunID: data.RunID, WorkspaceID: event.WorkspaceID, FlowName: data.DefinitionName, Status: data.Status, Conclusion: data.Conclusion, ConclusionTruncated: data.ConclusionTruncated, ActiveMillis: data.ActiveMillis, Usage: data.Usage, Failure: data.Failure, Artifacts: flowArtifacts(data.Outputs)}, true
	}
	if strings.TrimSpace(data.RunID) == "" || data.DeliverTo == nil {
		return FlowCompletion{}, false
	}
	chatID := strings.TrimSpace(data.DeliverTo.ExternalChatID)
	userID := strings.TrimSpace(data.DeliverTo.ExternalUserID)
	if data.DeliverTo.PlatformBotID != "" && (!automation.IsPlatformBotConnector(data.DeliverTo.PlatformBotID) || userID == "" || data.ExecutionGeneration == 0) {
		return FlowCompletion{}, false
	}
	if (chatID == "") == (userID == "") {
		return FlowCompletion{}, false
	}
	status := strings.TrimSpace(data.Status)
	if status == "" {
		status = strings.TrimPrefix(event.Type, "cowork.run.")
	}
	return FlowCompletion{
		PlatformBotID:       data.DeliverTo.PlatformBotID,
		ExecutionGeneration: data.ExecutionGeneration,
		Locator:             ChatLocator{ExternalChatID: chatID},
		ExternalUserID:      userID,
		RunID:               strings.TrimSpace(data.RunID),
		WorkspaceID:         strings.TrimSpace(event.WorkspaceID),
		FlowName:            strings.TrimSpace(data.DefinitionName),
		Status:              status,
		Conclusion:          data.Conclusion,
		ConclusionTruncated: data.ConclusionTruncated,
		ActiveMillis:        data.ActiveMillis,
		Usage:               data.Usage,
		Failure:             data.Failure,
		Artifacts:           flowArtifacts(data.Outputs),
	}, true
}

// flowArtifacts 按节点 ID 和字段名的顺序收集成功节点输出中的文件列表。同一个 URI
// 只保留一次。
func flowArtifacts(outputs map[string]map[string]json.RawMessage) []FlowArtifact {
	artifacts := []FlowArtifact{}
	seen := map[string]bool{}
	for _, nodeID := range slices.Sorted(maps.Keys(outputs)) {
		fields := outputs[nodeID]
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			var refs []FlowArtifact
			if json.Unmarshal(fields[field], &refs) != nil {
				continue
			}
			for _, ref := range refs {
				if strings.HasPrefix(ref.URI, "s3://") && strings.TrimSpace(ref.Name) != "" && !seen[ref.URI] {
					seen[ref.URI] = true
					artifacts = append(artifacts, ref)
				}
			}
		}
	}
	return artifacts
}

// FlowCompletionText 生成群消息。消息只带 Console 链接，不带预签名 URL：预签名
// URL 5 分钟后失效，并且绕过登录。consoleBase 为空时不写链接。
func FlowCompletionText(completion FlowCompletion, consoleBase string) string {
	flow := "流程"
	if name := strings.TrimSpace(completion.FlowName); name != "" {
		flow = "流程「" + name + "」"
	}
	lines := []string{flow + imgateway.RunStatusText(completion.Status)}
	if body := flowBody(completion); body != "" {
		lines = append(lines, body)
	}
	if completion.ActiveMillis != nil || completion.Usage != nil {
		lines = append(lines, "执行耗时："+flowDuration(completion.ActiveMillis)+" · 成本："+flowCost(completion.Usage))
	}
	runLink := FlowRunLink(consoleBase, completion.WorkspaceID, completion.RunID)
	lines = append(lines, flowArtifactLines(completion.Artifacts, runLink)...)
	if runLink != "" {
		lines = append(lines, "Run："+runLink)
	}
	return strings.Join(lines, "\n")
}

// flowBody 返回成功 Run 的结论或失败 Run 的净化后失败原因。
func flowBody(completion FlowCompletion) string {
	switch completion.Status {
	case "succeeded":
		if text := boundedFlowText(completion.Conclusion); text != "" {
			return "结论：" + text
		}
	case "failed":
		if text := boundedFlowText(SanitizeFailureMessage(completion.Failure)); text != "" {
			return "失败原因：" + text
		}
	}
	return ""
}

func boundedFlowText(value string) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > flowTextLimit {
		value = string([]rune(value)[:flowTextLimit]) + "…"
	}
	return value
}

// flowArtifactLines 每个产物一行：文件名和 Console 链接。超过上限的产物合并为一行。
func flowArtifactLines(artifacts []FlowArtifact, runLink string) []string {
	lines := []string{}
	for index, artifact := range artifacts {
		if index == flowArtifactLimit {
			lines = append(lines, "另有 "+strconv.Itoa(len(artifacts)-flowArtifactLimit)+" 个文件")
			break
		}
		line := "产物：" + artifact.Name
		if runLink != "" {
			line += " " + runLink + "?artifact=" + url.QueryEscape(artifact.URI)
		}
		lines = append(lines, line)
	}
	return lines
}

// FlowRunLink 生成 Console 中 Run 详情的链接。任一部分为空时返回空字符串。
func FlowRunLink(base, workspaceID, runID string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	workspaceID, runID = strings.TrimSpace(workspaceID), strings.TrimSpace(runID)
	if base == "" || workspaceID == "" || runID == "" {
		return ""
	}
	return base + "/w/" + url.PathEscape(workspaceID) + "/agents/runs/" + url.PathEscape(runID)
}

// FlowCompletionDedupeKey 是一次 Run 群消息的去重键。投影查询用同样的组成部分排除
// 已经入队的 Run。
func FlowCompletionDedupeKey(locator ChatLocator, runID string) string {
	return "flow-completed:" + locator.Provider + ":" + locator.TenantID + ":" + runID
}

// EnqueueFlowCompletion 把一次 Run 的结果放入发件箱。绑定不存在、已停用或不属于
// Run 的工作区时拒绝入队。群和已启用的私聊都可以作为去向。
func (application *Application) EnqueueFlowCompletion(ctx context.Context, locator ChatLocator, workspaceID, runID, text string) (Outbox, error) {
	return application.enqueueFlowCompletion(ctx, locator, workspaceID, runID, text, nil)
}

func (application *Application) enqueueFlowCompletion(ctx context.Context, locator ChatLocator, workspaceID, runID, text string, view *imgateway.FlowCompletionView) (Outbox, error) {
	if application == nil || strings.TrimSpace(runID) == "" || strings.TrimSpace(workspaceID) == "" {
		return Outbox{}, ErrInvalid
	}
	payload := outboxPayload{Provider: locator.Provider, TenantID: locator.TenantID, ExternalChatID: locator.ExternalChatID, Text: text, RunID: runID, WorkspaceID: strings.TrimSpace(workspaceID), FlowCompletion: view}
	return application.enqueueGroupNotice(ctx, locator, OutboxKindFlowCompleted, FlowCompletionDedupeKey(locator, runID), payload)
}

// enqueueGroupNotice 在绑定启用时写入一条不回复成员消息的通知。载荷带工作区时，
// 绑定还必须属于这个工作区。群和私聊都接受。
func (application *Application) enqueueGroupNotice(ctx context.Context, locator ChatLocator, kind, dedupe string, payload outboxPayload) (Outbox, error) {
	if !locator.valid() || strings.TrimSpace(payload.Text) == "" {
		return Outbox{}, ErrInvalid
	}
	binding, err := application.repository.GetChatBinding(ctx, locator.Provider, locator.TenantID, locator.ExternalChatID)
	if err != nil {
		return Outbox{}, err
	}
	chatType := binding.normalized().ChatType
	if !binding.Enabled || chatType != ChatTypeGroup && chatType != ChatTypeDirect || payload.WorkspaceID != "" && binding.WorkspaceID != payload.WorkspaceID {
		return Outbox{}, ErrForbidden
	}
	raw, _ := json.Marshal(payload)
	now := application.now().UTC()
	return application.repository.EnqueueOutbox(ctx, Outbox{ID: dedupe, DedupeKey: dedupe, Kind: kind, Payload: raw, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
}

// enqueueKnownUserNotice 把结果发给已经给机器人发过消息的成员。没有会话绑定。
func (application *Application) enqueueKnownUserNotice(ctx context.Context, completion FlowCompletion, text string) (Outbox, error) {
	provider := strings.TrimSpace(completion.Locator.Provider)
	tenantID := strings.TrimSpace(completion.Locator.TenantID)
	userID := strings.TrimSpace(completion.ExternalUserID)
	workspaceID := strings.TrimSpace(completion.WorkspaceID)
	runID := strings.TrimSpace(completion.RunID)
	if application == nil || provider == "" || tenantID == "" || userID == "" || workspaceID == "" || runID == "" || strings.TrimSpace(text) == "" {
		return Outbox{}, ErrInvalid
	}
	senders, err := application.repository.ListKnownSenders(ctx, workspaceID)
	if err != nil {
		return Outbox{}, err
	}
	if !senderKnown(senders, provider, tenantID, userID) {
		return Outbox{}, ErrForbidden
	}
	locator := ChatLocator{Provider: provider, TenantID: tenantID}
	payload := outboxPayload{Provider: provider, TenantID: tenantID, ExternalUserID: userID, Text: text, RunID: runID, WorkspaceID: workspaceID, FlowCompletion: completion.view}
	raw, _ := json.Marshal(payload)
	dedupe := FlowCompletionDedupeKey(locator, runID)
	now := application.now().UTC()
	return application.repository.EnqueueOutbox(ctx, Outbox{ID: dedupe, DedupeKey: dedupe, Kind: OutboxKindFlowCompleted, Payload: raw, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
}

func senderKnown(senders []KnownSender, provider, tenantID, userID string) bool {
	for _, sender := range senders {
		if sender.Provider == provider && sender.TenantID == tenantID && sender.ExternalUserID == userID {
			return true
		}
	}
	return false
}

// FlowCompletionRelay 把每个带去向的 Run 结果发到绑定的群。
type FlowCompletionRelay struct {
	source             FlowCompletionSource
	application        *Application
	consoleBase        string
	resolveConsoleBase func(context.Context) (string, error)
}

func NewFlowCompletionRelay(source FlowCompletionSource, application *Application, consoleBase string) (*FlowCompletionRelay, error) {
	if source == nil || application == nil {
		return nil, ErrInvalid
	}
	return &FlowCompletionRelay{source: source, application: application, consoleBase: consoleBase}, nil
}

// SetConsoleBaseResolver 设置发送 Run 结果前读取的控制台地址，须在 Run 前调用。
func (relay *FlowCompletionRelay) SetConsoleBaseResolver(resolve func(context.Context) (string, error)) {
	relay.resolveConsoleBase = resolve
}

func (relay *FlowCompletionRelay) Relay(ctx context.Context, completion FlowCompletion) (Outbox, error) {
	if relay == nil {
		return Outbox{}, ErrInvalid
	}
	if completion.Origin != nil {
		if text := []rune(completion.Conclusion); len(text) > 450 {
			completion.Conclusion = string(text[:450]) + "…"
			completion.ConclusionTruncated = true
		}
		if len(completion.Artifacts) > 3 {
			completion.Artifacts = completion.Artifacts[:3]
		}
	}
	base := relay.consoleBase
	if relay.resolveConsoleBase != nil {
		var err error
		base, err = relay.resolveConsoleBase(ctx)
		if err != nil {
			return Outbox{}, err
		}
	}
	text := FlowCompletionText(completion, base)
	completion.view = flowCompletionView(completion, base)
	if completion.Origin != nil {
		return relay.application.enqueueOriginCompletion(ctx, completion, text)
	}
	if completion.PlatformBotID != "" {
		return relay.application.enqueuePlatformCompletion(ctx, completion, text)
	}
	if strings.TrimSpace(completion.ExternalUserID) != "" {
		return relay.application.enqueueKnownUserNotice(ctx, completion, text)
	}
	return relay.application.enqueueFlowCompletion(ctx, completion.Locator, completion.WorkspaceID, completion.RunID, text, completion.view)
}

// Run 按 interval 轮询来源并入队，直到 ctx 结束。
func (relay *FlowCompletionRelay) Run(ctx context.Context, interval time.Duration, limit int, onError func(error)) {
	report := func(err error) {
		if err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
	}
	if relay == nil || interval <= 0 || limit <= 0 {
		report(ErrInvalid)
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		relay.relayPending(ctx, limit, report)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// relayPending 入队一批还没有发送的 Run 结果。
func (relay *FlowCompletionRelay) relayPending(ctx context.Context, limit int, report func(error)) {
	completions, err := relay.source.ListFlowCompletions(ctx, limit)
	report(err)
	for _, completion := range completions {
		_, err = relay.Relay(ctx, completion)
		report(err)
	}
}
