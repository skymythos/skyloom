package application

import (
	"context"
	"encoding/json"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (b webLedBridge) ResolveWorkTools(ctx context.Context, p identity.Principal, ws, conv, turn string) ([]agentruntime.RuntimeTool, error) {
	defs := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_replace_member", Version: "v1", Description: "按原命令准备同一角色的新绑定；旧成员必须 retiring 且原执行真实终止后才切换，未知执行继续阻止激活。", InputSchema: json.RawMessage(`{"type":"object","required":["commandId","agentId","replaceSessionId","expectedSetRevision"],"properties":{"commandId":{"type":"string","minLength":1},"agentId":{"type":"string","minLength":1},"replaceSessionId":{"type":"string","minLength":1},"expectedSetRevision":{"type":"integer","minimum":1},"releaseVersion":{"type":"string"}},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_work_status", Version: "v1", Description: "读取当前 Work 的需求版本、集合版本与成员绑定；不创建 Work。", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_change", Version: "v1", Description: "把影响工作的变更登记为新需求版本；普通侧聊不调用。", InputSchema: json.RawMessage(`{"type":"object","required":["commandId","expectedRequirementRevision","change"],"properties":{"commandId":{"type":"string","minLength":1},"expectedRequirementRevision":{"type":"integer","minimum":1},"targetSessionId":{"type":"string"},"change":{"type":"string","minLength":1,"maxLength":16000}},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_review", Version: "v1", Description: "记录指定委派对固定产物的审查。tested 只能为 false；模型文本或执行成功不能证明测试通过。", InputSchema: json.RawMessage(`{"type":"object","required":["delegationId","requirementRevision","artifactDigest","conclusion","tested"],"properties":{"delegationId":{"type":"string"},"requirementRevision":{"type":"integer","minimum":1},"artifactDigest":{"type":"string","minLength":1},"commitSha":{"type":"string"},"conclusion":{"type":"string","minLength":1},"evidenceRef":{"type":"string"},"tested":{"type":"boolean"}},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_delivery", Version: "v1", Description: "记录当前需求的确定产物摘要；tested=true 必须对应当前有效审查。Main 真实终态和完整收尾条件仍由服务器核对。", InputSchema: json.RawMessage(`{"type":"object","required":["expectedRequirementRevision","artifactDigest","tested"],"properties":{"expectedRequirementRevision":{"type":"integer","minimum":1},"artifactDigest":{"type":"string","minLength":1},"reviewReceiptId":{"type":"string"},"tested":{"type":"boolean"},"evidenceNote":{"type":"string"}},"additionalProperties":false}`)},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_retire_member", Version: "v1", Description: "停止为该成员接纳新委派；在途任务真实结束前仍是 retiring。", InputSchema: json.RawMessage(`{"type":"object","required":["sessionId","expectedSetRevision"],"properties":{"sessionId":{"type":"string","minLength":1},"expectedSetRevision":{"type":"integer","minimum":1}},"additionalProperties":false}`)},
	}
	for i := range defs {
		defs[i].OutputSchema = json.RawMessage(`{"type":"object","additionalProperties":true}`)
		defs[i].Timeout = 20 * time.Second
		defs[i].MaxOutputBytes = 64 << 10
	}
	tools, err := agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		root, err := b.fusionRoot(ctx, p, ws, conv, turn, false)
		if err != nil {
			return nil, err
		}
		return b.executeCoreWorkTool(ctx, p, root, turn, call)
	}))
	if err != nil {
		return nil, err
	}
	extra, err := b.resolveReportTools(ctx, p, ws, conv, turn)
	return append(tools, extra...), err
}

func (b webLedBridge) executeCoreWorkTool(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	switch call.Name {
	case "skymythos_work_status__v1":
		return b.workStatus(ctx, p, root, turn, call)
	case "skymythos_work_change__v1":
		return b.workChange(ctx, p, root, turn, call)
	case "skymythos_work_review__v1":
		return b.workReview(ctx, p, root, turn, call)
	case "skymythos_work_delivery__v1":
		return b.workDelivery(ctx, p, root, turn, call)
	case "skymythos_work_replace_member__v1":
		return b.workReplace(ctx, p, root, turn, call)
	case "skymythos_work_retire_member__v1":
		return b.workRetire(ctx, p, root, turn, call)
	default:
		return nil, collaborationrun.ErrInvalid
	}
}

func (b webLedBridge) workStatus(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	members, err := b.auto.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	if b.auto.mainTargets != nil {
		if err := b.auto.repo.AcknowledgeNativeRequirement(ctx, root.ID, turn, root.RequirementRevision); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{"rootId": root.ID, "state": root.State, "requirementRevision": root.RequirementRevision, "participantSetRevision": root.ParticipantSetRevision, "members": members})
}

func (b webLedBridge) workChange(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var q struct {
		CommandID string `json:"commandId"`
		Expected  int64  `json:"expectedRequirementRevision"`
		Target    string `json:"targetSessionId"`
		Change    string `json:"change"`
	}
	if json.Unmarshal(call.Arguments, &q) != nil {
		return nil, collaborationrun.ErrInvalid
	}
	value, err := b.auto.service.ApplyWorkChange(ctx, p, collaborationrun.WorkChangeInput{RootID: root.ID, CommandID: q.CommandID, SourceKind: collaborationrun.WorkChangeMain, ActorUserID: p.SubjectID, TargetSessionID: q.Target, ExpectedRequirementRevision: q.Expected, ContentDigest: roleAutoDigest(q.Change)})
	if err != nil {
		return nil, err
	}
	if b.auto.reports != nil {
		current, e := b.auto.repo.GetRoot(ctx, root.ID)
		if e != nil {
			return nil, e
		}
		if e = b.auto.reports.bindMaterials(ctx, p, current, turn); e != nil {
			return nil, e
		}
	}
	if b.auto.mainTargets != nil {
		if err := b.auto.repo.AcknowledgeNativeRequirement(ctx, root.ID, turn, value.AppliedRequirementRevision); err != nil {
			return nil, err
		}
	}
	return json.Marshal(value)
}

func (b webLedBridge) workReview(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var q struct {
		DelegationID        string `json:"delegationId"`
		RequirementRevision int64  `json:"requirementRevision"`
		ArtifactDigest      string `json:"artifactDigest"`
		CommitSHA           string `json:"commitSha"`
		Conclusion          string `json:"conclusion"`
		EvidenceRef         string `json:"evidenceRef"`
		Tested              bool   `json:"tested"`
	}
	if json.Unmarshal(call.Arguments, &q) != nil || q.Tested {
		return nil, collaborationrun.ErrInvalid
	}
	value, err := b.auto.service.RecordReview(ctx, p, collaborationrun.ReviewInput{RootID: root.ID, DelegationID: q.DelegationID, RequirementRevision: q.RequirementRevision, ArtifactDigest: q.ArtifactDigest, CommitSHA: q.CommitSHA, Conclusion: q.Conclusion, EvidenceRef: q.EvidenceRef, Tested: q.Tested})
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func (b webLedBridge) workDelivery(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var q struct {
		Expected int64  `json:"expectedRequirementRevision"`
		Artifact string `json:"artifactDigest"`
		Review   string `json:"reviewReceiptId"`
		Tested   bool   `json:"tested"`
		Note     string `json:"evidenceNote"`
	}
	if json.Unmarshal(call.Arguments, &q) != nil {
		return nil, collaborationrun.ErrInvalid
	}
	value, err := b.auto.service.RecordDelivery(ctx, p, collaborationrun.DeliveryInput{RootID: root.ID, ExpectedRequirementRevision: q.Expected, ArtifactDigest: q.Artifact, ReviewReceiptID: q.Review, Tested: q.Tested, EvidenceNote: q.Note})
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func (b webLedBridge) workReplace(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	return b.auto.ensureLedMember(ctx, p, root, call.Arguments)
}

func (b webLedBridge) workRetire(ctx context.Context, p identity.Principal, root collaborationrun.Root, turn string, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var q struct {
		Session  string `json:"sessionId"`
		Revision int64  `json:"expectedSetRevision"`
	}
	if json.Unmarshal(call.Arguments, &q) != nil {
		return nil, collaborationrun.ErrInvalid
	}
	value, err := b.auto.service.RetireMember(ctx, p, root.ID, q.Session, q.Revision)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
