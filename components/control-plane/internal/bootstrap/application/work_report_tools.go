package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

func (b webLedBridge) resolveReportTools(_ context.Context, p identity.Principal, ws, conv, turn string) ([]agentruntime.RuntimeTool, error) {
	if b.auto == nil || b.auto.reports == nil {
		return nil, nil
	}
	defs := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_start", Version: "v1", Description: "持续调研或报告任务开始时建立可追踪 Work；允许零专业成员。即时问答无需调用。", InputSchema: json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string","minLength":1,"maxLength":100}},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_report", Version: "v1", Description: "把本次明确交付的固定 Markdown 报告发回原群。飞书/Lark 通过工作区可用的 MCP 发布云文档并核验群阅读权限，connection 必须关联本人配置的 LARK_USER_ACCESS_TOKEN；Slack、企业微信、钉钉发送完整正文，不创建原生文档，完整消息超过 4500 字符或 8192 字节会失败。queued 仅表示入队，delivered 才表示送达。失败只重试该版本。", InputSchema: json.RawMessage(`{"type":"object","required":["commandId","title","summary","markdown"],"properties":{"commandId":{"type":"string","minLength":1,"maxLength":200},"title":{"type":"string","minLength":1,"maxLength":100},"summary":{"type":"string","maxLength":4000},"markdown":{"type":"string","minLength":1,"maxLength":524288},"citations":{"type":"array","maxItems":200,"items":{"type":"object","required":["id","materialId","location"],"properties":{"id":{"type":"string"},"materialId":{"type":"string"},"location":{"type":"string"}},"additionalProperties":false}},"connection":{"type":"object","required":["assetId","version","environmentId"],"properties":{"assetId":{"type":"string","minLength":1},"version":{"type":"string","minLength":1},"environmentId":{"type":"string","minLength":1}},"additionalProperties":false}},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_work_report_status", Version: "v1", Description: "读取本 Work 固定报告版本及真实群投递状态；queued 仅代表等待群投递，delivered 才代表已分享到群。", InputSchema: reportRefSchema},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_report_retry", Version: "v1", Description: "恢复本 Work 已生成报告的权限及原群发布，不重新创建报告、不重跑调研；文档创建结果未知时禁止盲重试。", InputSchema: reportRefSchema},
	}
	for i := range defs {
		defs[i].OutputSchema = json.RawMessage(`{"type":"object","additionalProperties":true}`)
		defs[i].Timeout = 120 * time.Second
		defs[i].MaxOutputBytes = 64 << 10
	}
	return agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return b.executeReportTool(identity.WithPrincipal(ctx, p), p, ws, conv, turn, call)
	}))
}

var reportRefSchema = json.RawMessage(`{"type":"object","required":["reportId"],"properties":{"reportId":{"type":"string","minLength":1}},"additionalProperties":false}`)

func (b webLedBridge) executeReportTool(ctx context.Context, p identity.Principal, ws, conv, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	switch call.Name {
	case "skymythos_work_start__v1":
		return b.startWork(ctx, p, ws, conv, turn, call.Arguments)
	case "skymythos_work_report__v1":
		return b.publishWorkReport(ctx, p, ws, conv, turn, call.Arguments)
	case "skymythos_work_report_status__v1", "skymythos_work_report_retry__v1":
		return b.reportReference(ctx, p, ws, conv, call)
	default:
		return nil, nativereport.ErrInvalid
	}
}

func (b webLedBridge) startWork(ctx context.Context, p identity.Principal, ws, conv, turn string, raw json.RawMessage) (json.RawMessage, error) {
	var q struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(raw, &q) != nil {
		return nil, nativereport.ErrInvalid
	}
	root, err := b.fusionRoot(ctx, p, ws, conv, turn, true)
	if err != nil {
		return nil, err
	}
	if err = b.auto.reports.store.Title(ctx, root.ID, q.Title); err != nil {
		return nil, err
	}
	if err = b.auto.reports.bindMaterials(ctx, p, root, turn); err != nil {
		return nil, err
	}
	cardState := "not_required"
	if root.Audience.Kind == "group" {
		cardState = "pending"
		if err = b.auto.reports.projectCard(ctx, p, root); err == nil {
			cardState = "queued"
		}
	}
	return json.Marshal(map[string]any{"rootId": root.ID, "state": root.State, "requirementRevision": root.RequirementRevision, "workCard": cardState})
}

func (b webLedBridge) publishWorkReport(ctx context.Context, p identity.Principal, ws, conv, turn string, raw json.RawMessage) (json.RawMessage, error) {
	var q nativereport.Input
	if json.Unmarshal(raw, &q) != nil {
		return nil, nativereport.ErrInvalid
	}
	root, err := b.fusionRoot(ctx, p, ws, conv, turn, true)
	if err != nil {
		return nil, err
	}
	scope, err := b.auto.reports.scope(ctx, p, root)
	if err != nil {
		return nil, err
	}
	if err = b.auto.reports.prepareReportMaterials(ctx, p, root, turn, &scope, &q); err != nil {
		return nil, err
	}
	v, err := b.auto.reports.service().Publish(ctx, scope, q)
	return reportToolResult(v, err)
}

func (b webLedBridge) reportReference(ctx context.Context, p identity.Principal, ws, conv string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var q struct {
		ID string `json:"reportId"`
	}
	if json.Unmarshal(call.Arguments, &q) != nil {
		return nil, nativereport.ErrInvalid
	}
	v, err := b.auto.reports.store.Get(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	root, err := b.auto.repo.GetRoot(ctx, v.RootID)
	if err != nil {
		return nil, err
	}
	if root.OwnerUserID != p.SubjectID || root.WorkspaceID != ws || root.ConversationID != conv {
		return nil, nativereport.ErrForbidden
	}
	if err = b.auto.reports.authorize(ctx, v.Scope); err != nil {
		return nil, err
	}
	if call.Name == "skymythos_work_report_retry__v1" {
		v, err = b.auto.reports.service().Retry(ctx, v.ID)
	}
	return reportToolResult(v, err)
}

func reportToolResult(v nativereport.Version, err error) (json.RawMessage, error) {
	if err == nil {
		return json.Marshal(v)
	}
	if v.ID == "" {
		if errors.Is(err, nativereport.ErrMessageSize) {
			return json.Marshal(map[string]any{"failureCode": "report.message_payload_too_large"})
		}
		return nil, err
	}
	code := "report.delivery_pending"
	if v.FailureCode != "" {
		code = v.FailureCode
	}
	switch {
	case errors.Is(err, nativereport.ErrUnknown):
		code = "report.document_creation_unknown"
	case errors.Is(err, nativereport.ErrPermission):
		code = "report.group_read_permission_unverified"
	case errors.Is(err, nativereport.ErrForbidden):
		code = "report.forbidden"
	case errors.Is(err, nativereport.ErrCapabilities):
		code = "report.mcp_capabilities_unavailable"
	}
	return json.Marshal(map[string]any{"report": v, "failureCode": code})
}

func (r *workReports) prepareReportMaterials(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, scope *nativereport.Scope, q *nativereport.Input) error {
	if err := r.bindMaterials(ctx, p, root, turn); err != nil {
		return err
	}
	if err := r.scopeMaterials(ctx, scope); err != nil {
		return err
	}
	var err error
	q.Materials, err = r.store.Materials(ctx, root.ID, root.RequirementRevision)
	if err != nil {
		return err
	}
	return r.renderReportMaterials(ctx, q)
}
func (r *workReports) renderReportMaterials(ctx context.Context, q *nativereport.Input) error {
	if q.Materials == nil || q.Materials.InputID == "" {
		return nil
	}
	if q.Materials.State != "" && q.Materials.State != "ready" {
		return nativereport.ErrConflict
	}
	input, err := r.materials.Input(ctx, q.Materials.InputID)
	if err != nil {
		return err
	}
	q.Markdown, err = nativereport.RenderCitations(q.Markdown, q.Citations, input)
	return err
}

func (r *workReports) authorizeIntakeMaterial(ctx context.Context, s nativereport.Scope) (bool, error) {
	var raw []byte
	var digest string
	err := r.store.Pool.QueryRow(ctx, `SELECT i.scope,coalesce(m.summary->>'digest','') FROM fusion_group_material_inputs m JOIN fusion_work_intakes i ON i.execution_id=m.execution_id WHERE m.id=$1 AND m.owner_id=$2 AND m.workspace_id=$3 AND i.root_id=$4`, s.MaterialInputID, s.OwnerID, s.WorkspaceID, s.RootID).Scan(&raw, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if digest != s.MaterialDigest {
		return true, nativereport.ErrConflict
	}
	var origin nativereport.Scope
	if json.Unmarshal(raw, &origin) != nil {
		return true, nativereport.ErrInvalid
	}
	if origin.GroupID != s.GroupID || origin.EmployeeID != s.EmployeeID {
		return true, nativereport.ErrForbidden
	}
	origin.RootID = s.RootID
	return true, r.authorizeSource(ctx, origin)
}

// 文档写入和群授权也重新验证原发起人、当前安装、原员工及群 allowlist。
// 复用群执行的当前授权，凭据轮换可以继续，换安装或换真人不能继承原请求。
type reportMessageChannels interface {
	ResolveMessageChannel(context.Context, string) (enterpriseconnector.MessageChannelConfig, error)
}

func reportSourceAuthority(channels reportMessageChannels, a *roleAutoRuntime, shared *groupChatIM) groupInvocationAuthority {
	return func(ctx context.Context, j groups.Invocation) (identity.Principal, error) {
		clone := *shared
		base := &clone
		var p identity.Principal
		var err error
		if j.Source.ManagedAgentID != "" {
			return p, nativereport.ErrForbidden
		}
		roots, ok := a.employees.(groupChatIMRoots)
		if !ok {
			return p, nativereport.ErrForbidden
		}
		base.roots = roots
		config, e := channels.ResolveMessageChannel(ctx, j.Source.OrganizationID)
		if e != nil {
			return p, e
		}
		if !config.MessageEnabled {
			return p, nativereport.ErrForbidden
		}
		channel := larkChannelBootstrap{Provider: config.ID, OrganizationID: config.OrganizationID, TenantID: config.ExternalTenantID, AppID: config.AppID, ConnectionID: config.OrganizationID + ":" + config.ID, Issuer: larkAPIDomain(config.Region, config.ID)}
		p, err = base.platformInvocationAuthority(channel)(ctx, j)
		if err != nil {
			return p, err
		}
		allowed, err := base.allowlist.ChatAllowed(ctx, j.Source.Provider, j.Source.TenantID, j.WorkspaceID, j.Source.ExternalGroupID)
		if err == nil && !allowed {
			err = nativereport.ErrForbidden
		}
		return p, err
	}
}

func (r *workReports) authorizeSource(ctx context.Context, s nativereport.Scope) error {
	if r.sourceAuthority == nil {
		return nativereport.ErrForbidden
	}
	var raw []byte
	err := r.store.Pool.QueryRow(ctx, `SELECT source FROM fusion_group_invocations WHERE id=$1 AND owner_id=$2 AND workspace_id=$3 AND group_id=$4 AND topic_id=$5 AND employee_id=$6 AND seq=$7`, s.InvocationID, s.OwnerID, s.WorkspaceID, s.GroupID, s.TopicID, s.EmployeeID, s.CutoffSeq).Scan(&raw)
	if err != nil {
		return err
	}
	var source groups.InvocationSource
	if json.Unmarshal(raw, &source) != nil {
		return nativereport.ErrInvalid
	}
	j := groups.Invocation{ID: s.InvocationID, OwnerID: s.OwnerID, WorkspaceID: s.WorkspaceID, GroupID: s.GroupID, TopicID: s.TopicID, EmployeeID: s.EmployeeID, Seq: s.CutoffSeq, Source: source}
	p, err := r.sourceAuthority(ctx, j)
	if err != nil {
		return err
	}
	if p.SubjectID != s.OwnerID {
		return nativereport.ErrForbidden
	}
	return r.authorizeMaterialSource(ctx, s)
}
