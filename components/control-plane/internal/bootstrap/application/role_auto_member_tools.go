package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

// 专业成员只获当前委派的帮助请求端口；不会复用 Main 的能力集合。
func (a *roleAutoRuntime) PrepareMemberTools(ctx context.Context, p identity.Principal, in managedruntime.StartRequest) (*managedrole.Coordinator, error) {
	if a == nil {
		return nil, nil
	}
	d, err := a.repo.GetDelegation(ctx, in.InvocationID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root, err := a.repo.GetRoot(ctx, d.RootID)
	if err != nil {
		return nil, err
	}
	if root.ContractVersion != collaborationrun.ContractFusionBot {
		return nil, nil
	}
	target, err := autoExecutionTarget(p.SubjectID, d.Execution)
	if err != nil {
		return nil, err
	}
	if root.OwnerUserID != p.SubjectID || root.WorkspaceID != in.Workspace.WorkspaceID || root.ConversationID != in.Workspace.ConversationID || d.TargetSessionID != in.SessionID || in.Target == nil || target != *in.Target {
		return nil, collaborationrun.ErrForbidden
	}
	tools, err := a.memberHelpTools(p, root, d)
	if err != nil {
		return nil, err
	}
	grantCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 24*time.Hour)
	grantCtx = executionenvironment.WithMachine(grantCtx, target.MachineID)
	server, closeGrant, err := a.bridge.Open(grantCtx, p, "role-help:"+d.ID, d.ID, root.WorkspaceID, tools)
	if err != nil {
		cancel()
		return nil, err
	}
	context.AfterFunc(grantCtx, func() { cancel(); closeGrant() })
	server.Name = "skymythos-work-member"
	return &managedrole.Coordinator{RootID: root.ID, Server: server}, nil
}

func (a *roleAutoRuntime) memberHelpTools(p identity.Principal, root collaborationrun.Root, d collaborationrun.Delegation) ([]agentruntime.RuntimeTool, error) {
	def := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_work_request_help", Version: "v1", Description: "登记当前委派的帮助请求。将请求写入最终回复后结束本轮，由 SkyBot 根据真实回执安排支持；此工具不创建任务、不招募、不委派。", InputSchema: json.RawMessage(`{"type":"object","required":["commandId","request"],"properties":{"commandId":{"type":"string","minLength":1,"maxLength":100},"request":{"type":"string","minLength":1,"maxLength":16000}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["recorded","delegationId"],"properties":{"recorded":{"type":"boolean"},"delegationId":{"type":"string"}},"additionalProperties":false}`), Timeout: 20 * time.Second, MaxOutputBytes: 4096}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{def}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		var q struct {
			CommandID string `json:"commandId"`
			Request   string `json:"request"`
		}
		if json.Unmarshal(call.Arguments, &q) != nil {
			return nil, collaborationrun.ErrInvalid
		}
		live, err := a.repo.GetRoot(ctx, root.ID)
		if err != nil {
			return nil, err
		}
		verdict, err := a.authority.CheckAuthority(ctx, live)
		if err != nil {
			return nil, err
		}
		if !verdict.Valid || verdict.Revoked || live.OwnerUserID != p.SubjectID {
			return nil, collaborationrun.ErrForbidden
		}
		if err := a.repo.RecordMemberHelp(ctx, live.ID, d.ID, d.TargetSessionID, q.CommandID, roleAutoDigest(q.Request)); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"recorded": true, "delegationId": d.ID})
	}))
}
