package taskruntime

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
)

func TestModelRuntimeFailureExplainsExecutionConfiguration(t *testing.T) {
	for _, entry := range []struct {
		prefix string
		handle func(http.ResponseWriter, *http.Request, error)
	}{{"chat", chatFailure}, {"role_agent", roleAgentFailure}} {
		for _, failure := range []struct {
			err  error
			code string
		}{{workspaceagent.ErrModelRuntimeUnconfigured, "model_runtime_unconfigured"}, {workspaceagent.ErrModelRuntimeUnavailable, "model_runtime_unavailable"}} {
			w := httptest.NewRecorder()
			entry.handle(w, httptest.NewRequest(http.MethodPost, "/", nil), fmt.Errorf("private diagnostic: %w", failure.err))
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), entry.prefix+"."+failure.code) || strings.Contains(w.Body.String(), "private diagnostic") {
				t.Fatalf("status=%d body=%s cause=%v", w.Code, w.Body.String(), failure.err)
			}
		}
	}
}

// 模型配置拒绝可能被上层业务错误包装；HTTP仍须说明实际执行CLI与能力问题。
func TestModelRuntimeFailureTakesPriorityOverGenericOperationErrors(t *testing.T) {
	for _, entry := range []struct {
		prefix  string
		handle  func(http.ResponseWriter, *http.Request, error)
		generic []error
	}{
		{"chat", chatFailure, []error{workspaceagent.ErrInvalid, workspaceagent.ErrCapabilityUnavailable}},
		{"role_agent", roleAgentFailure, []error{collaboration.ErrInvalid, collaboration.ErrExecutionUnavailable}},
	} {
		for _, failure := range []struct {
			err  error
			code string
		}{
			{workspaceagent.ErrModelRuntimeUnconfigured, "model_runtime_unconfigured"},
			{workspaceagent.ErrModelRuntimeUnavailable, "model_runtime_unavailable"},
		} {
			for _, generic := range entry.generic {
				w := httptest.NewRecorder()
				entry.handle(w, httptest.NewRequest(http.MethodPost, "/", nil), errors.Join(generic, failure.err))
				if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), entry.prefix+"."+failure.code) || !strings.Contains(w.Body.String(), "execution CLI") || strings.Contains(w.Body.String(), "default CLI") {
					t.Fatalf("generic=%v status=%d body=%s", generic, w.Code, w.Body.String())
				}
			}
		}
	}
}

func TestModelProtocolChangeFailureRequiresNewConversation(t *testing.T) {
	for _, entry := range []struct {
		prefix  string
		handle  func(http.ResponseWriter, *http.Request, error)
		generic error
	}{
		{"chat", chatFailure, workspaceagent.ErrInvalid},
		{"role_agent", roleAgentFailure, collaboration.ErrExecutionUnavailable},
	} {
		w := httptest.NewRecorder()
		failure := fmt.Errorf("private diagnostic: %w", workspaceagent.ErrModelProtocolChangeRequiresNewConversation)
		entry.handle(w, httptest.NewRequest(http.MethodPost, "/", nil), errors.Join(entry.generic, failure))
		body := w.Body.String()
		if w.Code != http.StatusConflict || !strings.Contains(body, entry.prefix+".model_protocol_change_requires_new_conversation") || !strings.Contains(body, "当前会话的模型协议已固定，请新建会话后切换此模型。") || strings.Contains(body, "private diagnostic") {
			t.Fatalf("status=%d body=%s", w.Code, body)
		}
	}
}
