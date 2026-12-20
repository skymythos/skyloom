package browserpreview

import (
	"context"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

type agentBinding struct{ workspace, conversation string }

// HoldAgent 将租约绑定到真实运行的聊天轮次；只有已允许的同一会话会阻止空闲回收。
// 释放只结束该轮租约，不关闭用户仍在查看的浏览器，也不向其他会话转移控制权。
func (s *Service) HoldAgent(workspace, conversation string) func() {
	binding := &agentBinding{workspace, conversation}
	s.mu.Lock()
	if !s.closed {
		s.agentHolds[binding] = struct{}{}
	}
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.agentHolds, binding)
			if s.current != nil && s.status.AgentWorkspaceID == workspace && s.status.AgentConversationID == conversation {
				s.current.expires = time.Now().Add(s.grace)
			}
		})
	}
}

func (s *Service) agentHeldLocked() bool {
	if !s.status.AgentControl {
		return false
	}
	for binding := range s.agentHolds {
		if binding.workspace == s.status.AgentWorkspaceID && binding.conversation == s.status.AgentConversationID {
			return true
		}
	}
	return false
}

// UseBrowser 只操作用户已交给当前会话的同一只可视浏览器，不创建实例或隐式启用控制。
// 操作互斥且可取消；人工接管先撤销准入，再等待在途操作退出，避免接管后还有迟到点击。
func (s *Service) UseBrowser(ctx context.Context, workspace, conversation string, input sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
	return s.UseBrowserAuthorized(ctx, workspace, conversation, input, nil)
}

// UseBrowserAuthorized 在取得操作权后重新核对本轮动态权限，防止排队期间的授权过期。
// authorize 由受信会话 MCP 绑定，不来自模型输入；直接本地 Driver 验收可使用 UseBrowser。
func (s *Service) UseBrowserAuthorized(ctx context.Context, workspace, conversation string, input sessiontools.BrowserInput, authorize func(context.Context) error) (sessiontools.BrowserResult, error) {
	if err := sessiontools.ValidateBrowserInput(input); err != nil {
		return sessiontools.BrowserResult{}, ErrInvalid
	}
	select {
	case s.agentGate <- struct{}{}:
		defer func() { <-s.agentGate }()
	case <-ctx.Done():
		return sessiontools.BrowserResult{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return sessiontools.BrowserResult{}, err
	}
	if authorize != nil {
		if err := authorize(ctx); err != nil {
			return sessiontools.BrowserResult{}, err
		}
	}
	s.mu.Lock()
	current, err := s.agentSessionLocked(workspace, conversation)
	if err != nil {
		s.mu.Unlock()
		return sessiontools.BrowserResult{}, err
	}
	operation, cancel := context.WithTimeout(ctx, 15*time.Second)
	stop := current.interrupt(cancel)
	done := make(chan struct{})
	current.agentCancel, current.agentDone = cancel, done
	s.wait.Add(1)
	s.mu.Unlock()
	defer func() {
		stop()
		cancel()
		s.mu.Lock()
		if current.agentDone == done {
			current.agentCancel, current.agentDone = nil, nil
		}
		current.expires = time.Now().Add(s.grace)
		s.mu.Unlock()
		close(done)
		s.wait.Done()
	}()
	if err := operation.Err(); err != nil {
		return sessiontools.BrowserResult{}, err
	}
	return current.runtime.UseBrowser(operation, input)
}

func (s *Service) agentSessionLocked(workspace, conversation string) (*session, error) {
	if !s.agentSessionRunningLocked() {
		return nil, ErrConflict
	}
	if !s.status.AgentSupported || s.current.runtime.UseBrowser == nil {
		return nil, ErrAgentUnsupported
	}
	if !s.agentBindingMatchesLocked(workspace, conversation) {
		return nil, ErrAgentControl
	}
	return s.current, nil
}

func (s *Service) agentSessionRunningLocked() bool {
	return !s.closed && s.current != nil && s.current.ctx.Err() == nil && s.status.State == "running"
}

func (s *Service) agentBindingMatchesLocked(workspace, conversation string) bool {
	return s.status.AgentControl && workspace != "" && conversation != "" && workspace == s.status.AgentWorkspaceID && conversation == s.status.AgentConversationID
}

func (s *Service) enableAgentLocked(ctx context.Context, command runnerv1.BrowserPreviewCommand) error {
	if s.status.State != "running" || s.current == nil {
		return ErrConflict
	}
	if !s.status.AgentSupported {
		return ErrAgentUnsupported
	}
	if s.status.AgentControl || s.status.AgentViewOnly || s.current.agentDone != nil {
		if err := s.disableAgentLocked(ctx); err != nil {
			return err
		}
	}
	// 同步命令的失败也可能是结果不确定；在确认恢复前保留可重试接管入口。
	s.status.AgentViewOnly = true
	if err := s.setAgentViewOnlyLocked(ctx, true); err != nil {
		s.status.Revision++
		s.status.UpdatedAt = time.Now().UTC()
		return err
	}
	s.status.AgentControl = true
	s.status.AgentWorkspaceID = command.WorkspaceID
	s.status.AgentConversationID = command.ConversationID
	if s.current.runtime.BindDownloads != nil {
		s.current.runtime.BindDownloads(command.WorkspaceID, command.ConversationID)
	}
	s.status.Revision++
	s.status.UpdatedAt = time.Now().UTC()
	return nil
}

func (s *Service) disableAgentLocked(ctx context.Context) error {
	current := s.current
	done := current.agentDone
	s.clearAgentLocked()
	s.status.Revision++
	s.status.UpdatedAt = time.Now().UTC()
	if done == nil {
		return s.restoreManualInputLocked(ctx)
	}
	s.mu.Unlock()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	s.mu.Lock()
	if s.current != current || current.ctx.Err() != nil {
		return ErrConflict
	}
	if err == nil {
		err = s.restoreManualInputLocked(ctx)
	}
	return err
}

func (s *Service) restoreManualInputLocked(ctx context.Context) error {
	if err := s.setAgentViewOnlyLocked(ctx, false); err != nil {
		return err
	}
	s.status.AgentViewOnly = false
	s.status.Revision++
	s.status.UpdatedAt = time.Now().UTC()
	return nil
}

func (s *Service) setAgentViewOnlyLocked(ctx context.Context, enabled bool) error {
	current := s.current
	if current.runtime.SetViewOnly == nil {
		return nil
	}
	operation, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := current.interrupt(cancel)
	defer stop()
	s.mu.Unlock()
	err := current.runtime.SetViewOnly(operation, enabled)
	s.mu.Lock()
	if s.closed || s.current != current || current.ctx.Err() != nil || s.status.State != "running" {
		return ErrConflict
	}
	return err
}

func (s *Service) clearAgentLocked() {
	if s.current != nil && s.current.agentCancel != nil {
		s.current.agentCancel()
	}
	s.status.AgentControl = false
	s.status.AgentWorkspaceID, s.status.AgentConversationID = "", ""
}
