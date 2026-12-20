package browserpreview

import (
	"context"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// Apply 受理幂等命令；生命周期动作不继承 HTTP 请求取消，交由 Service 监督。
func (s *Service) Apply(ctx context.Context, command runnerv1.BrowserPreviewCommand) (runnerv1.BrowserPreviewStatus, error) {
	if err := validateCommand(command); err != nil {
		return s.Status(), err
	}
	s.commands.Lock()
	defer s.commands.Unlock()
	s.mu.Lock()
	if err := s.admitLocked(command); err != nil {
		s.mu.Unlock()
		return s.Status(), err
	}
	if _, found := s.previousLocked(command.OperationID); found {
		s.mu.Unlock()
		return s.Status(), nil
	}
	err := s.applyLocked(ctx, command)
	if err == nil {
		s.operations = append(s.operations, operation{command})
		if len(s.operations) > 64 {
			s.operations = s.operations[1:]
		}
	}
	s.mu.Unlock()
	return s.Status(), err
}

func (s *Service) admitLocked(command runnerv1.BrowserPreviewCommand) error {
	if s.closed {
		return ErrClosed
	}
	if previous, found := s.previousLocked(command.OperationID); found {
		if previous != command {
			return ErrConflict
		}
		return nil
	}
	if command.ExpectedRevision != s.status.Revision {
		return ErrConflict
	}
	if command.Action == "start" {
		return nil
	}
	if command.Action == "stop" && s.current == nil {
		return nil
	}
	return s.matchSessionLocked(command.SessionID)
}
func (s *Service) matchSessionLocked(id string) error {
	if s.current == nil {
		return ErrConflict
	}
	if id != s.current.id || s.current.ctx.Err() != nil {
		return ErrConflict
	}
	return nil
}

func (s *Service) applyLocked(ctx context.Context, command runnerv1.BrowserPreviewCommand) error {
	switch command.Action {
	case "start":
		return s.startLocked(command)
	case "stop":
		if s.current != nil {
			s.clearAgentLocked()
			s.current.cancel()
			s.status.State = "stopping"
			s.status.SessionID = ""
			s.status.Revision++
			s.status.UpdatedAt = time.Now().UTC()
		}
		return nil
	case "heartbeat":
		s.current.expires = time.Now().Add(s.grace)
		return nil
	case "agent-enable":
		return s.enableAgentLocked(ctx, command)
	case "agent-disable":
		return s.disableAgentLocked(ctx)
	default:
		current := s.current
		if s.status.State != "running" || current.runtime.Control == nil {
			return ErrConflict
		}
		if s.status.AgentControl || s.status.AgentViewOnly || current.agentDone != nil {
			return ErrAgentControl
		}
		// 控制串行锁仍持有；释放状态锁避免 CDP I/O 阻塞 stop/状态和运行结束。
		s.mu.Unlock()
		operationCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		stop := current.interrupt(cancel)
		err := current.runtime.Control(operationCtx, command)
		stop()
		cancel()
		s.mu.Lock()
		return err
	}
}

func (s *Service) previousLocked(id string) (runnerv1.BrowserPreviewCommand, bool) {
	for _, op := range s.operations {
		if op.command.OperationID == id {
			return op.command, true
		}
	}
	return runnerv1.BrowserPreviewCommand{}, false
}

func validateCommand(c runnerv1.BrowserPreviewCommand) error {
	if c.OperationID == "" || len(c.OperationID) > 128 || c.ExpectedRevision == 0 {
		return ErrInvalid
	}
	allowed := runnerv1.BrowserPreviewCommand{Action: c.Action, OperationID: c.OperationID, ExpectedRevision: c.ExpectedRevision, SessionID: c.SessionID}
	if !allowPayload(c, &allowed) {
		return ErrInvalid
	}
	if allowed != c {
		return ErrInvalid
	}
	return nil
}
func allowPayload(c runnerv1.BrowserPreviewCommand, allowed *runnerv1.BrowserPreviewCommand) bool {
	switch c.Action {
	case "start":
		allowed.WorkspaceID, allowed.ConversationID = c.WorkspaceID, c.ConversationID
		return (c.WorkspaceID == "") == (c.ConversationID == "")
	case "stop", "heartbeat":
		return true
	case "agent-enable":
		allowed.WorkspaceID, allowed.ConversationID = c.WorkspaceID, c.ConversationID
		return c.WorkspaceID != "" && c.ConversationID != ""
	case "agent-disable":
		return true
	case "navigate":
		allowed.URL = c.URL
		return validNavigationURL(c.URL)
	case "text":
		allowed.Text = c.Text
		return validText(c.Text)
	case "file":
		return allowFilePayload(c, allowed)
	default:
		return false
	}
}
func validText(text string) bool { return text != "" && len(text) <= 16384 && utf8.ValidString(text) }
func allowFilePayload(c runnerv1.BrowserPreviewCommand, allowed *runnerv1.BrowserPreviewCommand) bool {
	allowed.WorkspaceID, allowed.ConversationID, allowed.Scope, allowed.Path = c.WorkspaceID, c.ConversationID, c.Scope, c.Path
	if c.WorkspaceID == "" || c.ConversationID == "" || c.Path == "" {
		return false
	}
	if !validFileName(c.Path) {
		return false
	}
	switch c.Scope {
	case "project", "repositories", "inputs", "artifacts":
		return true
	default:
		return false
	}
}

func validNavigationURL(raw string) bool {
	if raw == "about:blank" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 8192 && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && !strings.ContainsAny(raw, "\x00\r\n")
}

func validFileName(name string) bool {
	if name == "" {
		return true
	}
	if strings.HasPrefix(name, "/") || path.Clean(name) != name || strings.ContainsAny(name, "\\\x00\r\n%") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".." || part == "." || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}
