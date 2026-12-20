package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// syncSingleFlowSubscription 写入或停用非 event 触发器的 flow-<definitionId> 单条订阅。
func (s *Service) syncSingleFlowSubscription(ctx context.Context, p iam.Principal, def automation.Definition) error {
	id := flowSubscriptionID(def.ID)
	entry, ok := flowEntryFor(def.Trigger)
	if !ok {
		return s.Events.disableFlowSubscription(ctx, def.WorkspaceID, id)
	}
	mapping := map[string]string{}
	if entry == webhookEntry {
		for _, field := range automation.ParameterFields(def.Graph) {
			mapping[field.Name] = field.Name
		}
	}
	return s.Events.upsertFlowSubscription(ctx, automation.Subscription{ID: id, WorkspaceID: def.WorkspaceID, Enabled: true,
		Source: entry.sourceOf(def.WorkspaceID, def.ID), Type: entry.eventType, DefinitionID: def.ID,
		Revision: def.Revision, CreatedBy: p.SubjectID, Inputs: map[string]any{}, Mapping: mapping})
}

// syncEventFlowTrigger 让 event 触发器的派生订阅集合与发布内容一致：
// 每个 (connectorId, eventType) 一条订阅写为启用；集合外旧的派生订阅停用（代次加一，
// 按旧代次冻结的路由在准入时取消）；旧 flow-<definitionId> 单订阅也停用，因为触发器
// 已经不再使用 Webhook 或定时入口。部分失败时重复发布可以重试，upsert 与停用都幂等。
func (s *Service) syncEventFlowTrigger(ctx context.Context, p iam.Principal, def automation.Definition) error {
	provider, err := s.eventConnectorProvider(ctx, def.Trigger.ConnectorID)
	if err != nil {
		return err
	}
	subscriptions := eventFlowSubscriptions(provider, p, def)
	keepIDs := make([]string, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		if err = s.Events.upsertFlowSubscription(ctx, subscription); err != nil {
			return err
		}
		keepIDs = append(keepIDs, subscription.ID)
	}
	if err = s.Events.disableFlowSubscription(ctx, def.WorkspaceID, flowSubscriptionID(def.ID)); err != nil {
		return err
	}
	return s.Events.disableDerivedSubscriptionsExcept(ctx, def.WorkspaceID, def.ID, keepIDs)
}

// eventFlowSubscriptions 计算 event 触发器的目标订阅集合。每个订阅只匹配一个精确事件类型，
// 所以同一事件最多命中同一定义的一条订阅，不会重复创建 Run。执行身份是发布者。
func eventFlowSubscriptions(provider string, p iam.Principal, def automation.Definition) []automation.Subscription {
	trigger := def.Trigger
	mapping := maps.Clone(trigger.Mapping)
	if mapping == nil {
		mapping = map[string]string{}
	}
	eventTypes := normalizedEventTypes(trigger.EventTypes)
	subscriptions := make([]automation.Subscription, 0, len(eventTypes))
	for _, eventType := range eventTypes {
		subscriptions = append(subscriptions, automation.Subscription{
			ID:           eventSubscriptionID(def.ID, trigger.ConnectorID, eventType),
			WorkspaceID:  def.WorkspaceID,
			Enabled:      true,
			Source:       ConnectorEventSource(provider, trigger.ConnectorID),
			Type:         eventType,
			Subject:      trigger.Subject,
			Filters:      trigger.Filters,
			DefinitionID: def.ID,
			Revision:     def.Revision,
			CreatedBy:    p.SubjectID,
			Inputs:       map[string]any{},
			Mapping:      mapping,
			Derived:      true,
		})
	}
	return subscriptions
}

// upsertFlowSubscription 写入派生的订阅。内容不变时不更新，代次也不变；内容变化时代次加一，
// 所以按旧代次冻结的路由在准入时被取消。
const upsertFlowSubscriptionSQL = `INSERT INTO cowork_event_subscriptions AS s(workspace_id,id,generation,body) VALUES($1,$2,1,jsonb_set($3::jsonb,'{generation}','1'))
ON CONFLICT(workspace_id,id) DO UPDATE SET generation=s.generation+1,body=jsonb_set(EXCLUDED.body,'{generation}',to_jsonb(s.generation+1))
WHERE (s.body-'generation') IS DISTINCT FROM (EXCLUDED.body-'generation')`

func (q *EventQueue) upsertFlowSubscription(ctx context.Context, s automation.Subscription) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = q.Store.Pool.Exec(ctx, upsertFlowSubscriptionSQL, s.WorkspaceID, s.ID, raw)
	return err
}

// disableFlowSubscription 禁用派生的订阅。没有订阅或订阅已禁用时不做任何事。
func (q *EventQueue) disableFlowSubscription(ctx context.Context, workspaceID, id string) error {
	_, err := q.Store.Pool.Exec(ctx, `UPDATE cowork_event_subscriptions SET generation=generation+1,body=body || jsonb_build_object('enabled',false,'generation',generation+1) WHERE workspace_id=$1 AND id=$2 AND body->>'enabled'='true'`, workspaceID, id)
	return err
}

// disableDerivedSubscriptionsExcept 停用该定义派生、但不在 keepIDs 中的事件订阅（代次加一），
// 只处理启用中的行，所以重复调用不改变代次。
//
// 原因：只按 definitionId 修正则会误伤用户手工创建、指向同一定义的订阅。派生订阅由
// derived 标记识别；旧数据没有标记时按 flow-<definitionId>-evt- 前缀兜底。前缀用
// starts_with 按字面比较，因为 definition ID 允许 "_"，LIKE 会把它当成通配符。
//
// input → output：
//
//	(workspace, "triage", keep=["flow-triage-evt-aaaa"]) → 该定义的其它派生命中 enabled=false，
//	generation+1；手工订阅（无 derived 标记、ID 无该前缀）保持不变。
func (q *EventQueue) disableDerivedSubscriptionsExcept(ctx context.Context, workspaceID, definitionID string, keepIDs []string) error {
	if keepIDs == nil {
		keepIDs = []string{}
	}
	_, err := q.Store.Pool.Exec(ctx, `UPDATE cowork_event_subscriptions SET generation=generation+1,body=body || jsonb_build_object('enabled',false,'generation',generation+1)
WHERE workspace_id=$1 AND body->>'definitionId'=$2 AND body->>'enabled'='true' AND (body->>'derived'='true' OR starts_with(id,$3)) AND NOT (id = ANY($4))`,
		workspaceID, definitionID, derivedEventSubscriptionPrefix(definitionID), keepIDs)
	return err
}

// FlowTrigger 返回已发布编排的触发方式。webhook 和 event 返回入口地址；可写成员
// 得到 Flow 专属签名密钥。event 不返回平台共享密钥。
func (s *Service) FlowTrigger(ctx context.Context, p iam.Principal, workspace, definitionID string) (FlowTriggerView, error) {
	if !allowed(p, workspace, false) {
		return FlowTriggerView{}, ErrForbidden
	}
	if s.Store == nil {
		return FlowTriggerView{}, ErrUnavailable
	}
	if _, err := s.Store.GetDefinition(ctx, workspace, definitionID); err != nil {
		return FlowTriggerView{}, err
	}
	revision, err := s.Store.LatestRevision(ctx, workspace, definitionID)
	if err != nil {
		return FlowTriggerView{}, err
	}
	view := FlowTriggerView{Kind: automation.TriggerManual}
	trigger := revision.Definition.Trigger
	if trigger != nil {
		view.Kind = trigger.Kind
	}
	switch view.Kind {
	case automation.TriggerWebhook:
		baseURL, baseErr := s.Webhooks.publicBaseURL(ctx)
		if baseErr != nil {
			return FlowTriggerView{}, baseErr
		}
		view.WebhookURL = strings.TrimRight(baseURL, "/") + flowIngressPath(workspace, definitionID)
		if p.CanWriteWorkspace(workspace) {
			view.Secret, err = flowWebhookSecret(s.Webhooks.RootSecret, workspace, definitionID)
		}
	case automation.TriggerEvent:
		err = s.eventTriggerView(ctx, p, workspace, trigger, &view)
	}
	return view, err
}

// eventTriggerView 返回全局入口及已发布的订阅信息；Connector 停用后仍保留这些信息。
// 全局密钥由平台管理 API 提供，不随工作区触发器查询返回。
func (s *Service) eventTriggerView(ctx context.Context, p iam.Principal, workspace string, trigger *automation.Trigger, view *FlowTriggerView) error {
	view.ConnectorID = trigger.ConnectorID
	view.EventTypes = normalizedEventTypes(trigger.EventTypes)
	baseURL, err := s.Webhooks.publicBaseURL(ctx)
	if err != nil {
		return err
	}
	view.WebhookURL = strings.TrimRight(baseURL, "/") + GlobalConnectorEventIngressPath(trigger.ConnectorID)
	// 全局签名密钥只由平台管理 API 返回；Flow 查询不返回共享凭据。
	return nil
}

// FlowSources 解析编排入口 flows/<workspaceId>/<definitionId> 和 flow-schedules/<workspaceId>/<definitionId>。
// 工作区来自路径，但只有该工作区中启用、来源与入口一致的订阅才能解析，密钥也绑定工作区，
// 所以调用方不能借用另一个工作区的定义。解析不写入任何状态。
type FlowSources struct{ Service *Service }

func (f FlowSources) ResolveIngressSource(ctx context.Context, path string) (IngressSource, bool) {
	entry, workspace, definitionID, ok := parseFlowIngressPath(path)
	if !ok || f.Service == nil || f.Service.Events == nil {
		return IngressSource{}, false
	}
	secret, err := entry.secret(f.Service.Webhooks.RootSecret, workspace, definitionID)
	if err != nil {
		return IngressSource{}, false
	}
	sub, err := readJSON[automation.Subscription](f.Service.Events.Store.Pool.QueryRow(ctx, `SELECT body FROM cowork_event_subscriptions WHERE workspace_id=$1 AND id=$2`, workspace, flowSubscriptionID(definitionID)))
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.Error("Fusion Agents flow ingress lookup failed", "workspaceId", workspace, "definitionId", definitionID)
	}
	if err != nil || !sub.Enabled || sub.Source != entry.sourceOf(workspace, definitionID) {
		return IngressSource{}, false
	}
	return IngressSource{WorkspaceID: workspace, Source: sub.Source, Type: sub.Type, Secret: secret}, true
}

// parseFlowIngressPath 拆分 <入口前缀><workspaceId>/<definitionId>。多一层或少一层路径都不是编排入口。
func parseFlowIngressPath(path string) (flowEntry, string, string, bool) {
	for _, entry := range []flowEntry{webhookEntry, scheduleEntry} {
		rest, found := strings.CutPrefix(path, entry.path)
		if !found {
			continue
		}
		parts := strings.Split(rest, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" || len(parts[0]) > 100 || len(parts[1]) > 100 {
			return flowEntry{}, "", "", false
		}
		return entry, parts[0], parts[1], true
	}
	return flowEntry{}, "", "", false
}
