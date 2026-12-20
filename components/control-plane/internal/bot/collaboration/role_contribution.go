package collaboration

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

// SetContributions 在开放入口前绑定文件队列，队列本身从本服务只读验证原执行完成结果。
func (s *Service) SetContributions(store *rolememory.Contributions) error {
	if s == nil || store == nil || s.contributions != nil {
		return ErrInvalid
	}
	s.contributions = store
	return nil
}

// ResolveContribution 不接收正文或客户端 scope。活动意图只能 Poll 原执行，Ready 则
// 使用已持久的完成投影；两条路径均复核当前 owner、固定 Release、项目与受众。
func (s *Service) ResolveContribution(ctx context.Context, principal identity.Principal, sessionID, invocationID string) (rolememory.ContributionSource, error) {
	current, err := s.repository.GetSession(ctx, sessionID)
	if err != nil {
		return rolememory.ContributionSource{}, err
	}
	if current.UserID != principal.SubjectID || current.LastInvocationID != invocationID || !usesRoleMemory(current.Agent) || current.MemoryIntent == nil || current.MemoryIntent.Phase != MemoryPhaseFrozen || current.LastInvocationTurnID == "" {
		return rolememory.ContributionSource{}, rolememory.ErrForbidden
	}
	text := current.LastOutput
	if invocationActive(current) {
		async, ok := s.invoker.(AsyncInvoker)
		id := originalExecutionID(current)
		if !ok || id == "" {
			return rolememory.ContributionSource{}, rolememory.ErrUnavailable
		}
		output, readErr := async.Poll(ctx, principal, cloneAgentLock(current.Agent), InvokeInput{ExecutionBinding: cloneExecutionBinding(current.ExecutionBinding), ExecutionTarget: cloneExecutionTarget(current.ExecutionTarget), InvocationID: invocationID, ConversationID: current.ConversationID, SessionID: current.ID, TurnID: current.LastInvocationTurnID, ExecutionID: id})
		if readErr != nil {
			return rolememory.ContributionSource{}, readErr
		}
		if output.Status != SessionReady || output.ExecutionID != id {
			return rolememory.ContributionSource{}, rolememory.ErrUnavailable
		}
		text = output.Text
	} else if current.Status != SessionReady || !provenTerminal(current) {
		return rolememory.ContributionSource{}, rolememory.ErrForbidden
	}
	probe := cloneSession(current)
	probe.LastOutput = strings.TrimSpace(text)
	if err = s.authorizeRoleOutput(ctx, principal, probe); err != nil {
		if errors.Is(err, ErrForbidden) {
			return rolememory.ContributionSource{}, rolememory.ErrForbidden
		}
		return rolememory.ContributionSource{}, err
	}
	return rolememory.ContributionSource{SessionID: current.ID, InvocationID: invocationID, ConversationID: current.ConversationID, TurnID: current.LastInvocationTurnID, Frame: current.MemoryIntent.Frame, SnapshotDigest: current.MemoryIntent.SnapshotDigest, Text: strings.TrimSpace(text)}, nil
}
