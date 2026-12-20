package taskruntime

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func TestChatFailurePreservesWorkspacePreparationConflict(t *testing.T) {
	// 已清理 Thread 的准备入口返回冲突，不能在聊天受理时误报为内部故障。
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat/send", nil)
	chatFailure(response, request, fmt.Errorf("prepare Thread: %w", conversationworkspace.ErrConflict))
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"chat.conflict"`) {
		t.Fatalf("workspace conflict response: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestChatFailureMapsMemoryUnavailableToServiceUnavailable(t *testing.T) {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat/send", nil)
	err := fmt.Errorf("freeze Workspace Agent Personal Memory: %w", errors.Join(personalmemory.ErrUnavailable, store.ErrUnavailable))
	chatFailure(response, request, err)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"code":"chat.memory_unavailable"`) {
		t.Fatalf("memory unavailable response: status=%d body=%s", response.Code, response.Body.String())
	}
}
