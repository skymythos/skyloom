package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type stubExecutionPrefChatService struct {
	*snapshotChat
	prefs workspaceagent.ExecutionPreferences
	model workspaceagent.ModelRef
}

func (s *stubExecutionPrefChatService) ListAvailableModels(_ context.Context, _ iam.Principal, _ string, _ workspaceagent.ConversationType, _ string) (workspaceagent.AvailableModels, error) {
	return workspaceagent.AvailableModels{
		Models:          []workspaceagent.AvailableModel{{ModelRef: s.model, DisplayName: "Claude Sonnet", ModelID: "claude-sonnet"}},
		DefaultModelRef: &s.model,
	}, nil
}

func (s *stubExecutionPrefChatService) ReadNativeConfiguration(_ context.Context, _ iam.Principal, _ workspaceagent.NativeConfigurationRequest) (*native.SessionConfiguration, error) {
	s.mu.Lock()
	s.reads++
	s.mu.Unlock()
	return &native.SessionConfiguration{
		WorkModes:       []native.WorkModeOption{{ID: "default", Name: "Default"}},
		CurrentWorkMode: "default",
	}, nil
}

func (s *stubExecutionPrefChatService) GetExecutionPreferences(_ context.Context, p iam.Principal, workspaceID string) (workspaceagent.ExecutionPreferences, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(workspaceID) {
		return workspaceagent.ExecutionPreferences{}, workspaceagent.ErrForbidden
	}
	return s.prefs, nil
}

func (s *stubExecutionPrefChatService) UpdateExecutionPreferences(_ context.Context, p iam.Principal, req workspaceagent.UpdateExecutionPreferencesRequest) (workspaceagent.ExecutionPreferences, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(req.WorkspaceID) {
		return workspaceagent.ExecutionPreferences{}, workspaceagent.ErrForbidden
	}
	if req.DefaultRuntimeID != "" {
		s.prefs.DefaultRuntimeID = req.DefaultRuntimeID
	}
	if req.ModelRef != nil {
		copied := *req.ModelRef
		s.prefs.DefaultModelRef = &copied
		if s.prefs.RuntimeModels == nil {
			s.prefs.RuntimeModels = map[string]workspaceagent.ModelRef{}
		}
		s.prefs.RuntimeModels[req.RuntimeID] = copied
	}
	s.prefs.Revision++
	return s.prefs, nil
}

func TestChatExecutionPreferencesEndpointAndSnapshotRefresh(t *testing.T) {
	model := workspaceagent.ModelRef{GatewayID: "gw", Model: "claude-sonnet"}
	base := newSnapshotChat()
	base.models = 1
	svc := &stubExecutionPrefChatService{snapshotChat: base, model: model}
	h := New(Services{Chat: svc})

	// 1. 首次读取 snapshot。
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","snapshot":true}`)))
	if w1.Code != http.StatusOK {
		t.Fatalf("first snapshot status=%d body=%s", w1.Code, w1.Body.String())
	}
	initialReads := svc.reads
	if initialReads == 0 {
		t.Fatalf("expected snapshot probe reads > 0")
	}

	// 2. 更新偏好为 claude + claude-sonnet。
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, authenticatedRequest(http.MethodPost, "/api/v1/chat/execution-preferences-update", []byte(`{"workspaceId":"w","defaultRuntimeId":"claude","runtimeId":"claude","modelRef":{"gatewayId":"gw","model":"claude-sonnet"}}`)))
	if w2.Code != http.StatusOK {
		t.Fatalf("update preferences status=%d body=%s", w2.Code, w2.Body.String())
	}
	var updatedEnv struct {
		Code string                              `json:"code"`
		Data workspaceagent.ExecutionPreferences `json:"data"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &updatedEnv); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updatedEnv.Data.DefaultRuntimeID != "claude" || updatedEnv.Data.Revision != 1 || updatedEnv.Data.RuntimeModels["claude"] != model {
		t.Fatalf("unexpected updated preferences: %#v", updatedEnv.Data)
	}

	// 3. 再次读取带缓存的 snapshot，应在不击穿配置探测缓存的情况下附带最新 executionPreferences。
	w3 := httptest.NewRecorder()
	h.ServeHTTP(w3, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","snapshot":true}`)))
	if w3.Code != http.StatusOK {
		t.Fatalf("second snapshot status=%d body=%s", w3.Code, w3.Body.String())
	}
	var configEnv struct {
		Code string            `json:"code"`
		Data chatConfiguration `json:"data"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &configEnv); err != nil {
		t.Fatalf("decode config response: %v", err)
	}
	if configEnv.Data.ExecutionPreferences == nil || configEnv.Data.ExecutionPreferences.DefaultRuntimeID != "claude" || configEnv.Data.ExecutionPreferences.Revision != 1 {
		t.Fatalf("expected latest executionPreferences on cached snapshot, got %#v", configEnv.Data.ExecutionPreferences)
	}
	if svc.reads != initialReads {
		t.Fatalf("expected snapshot cache hit (reads=%d), got reads=%d", initialReads, svc.reads)
	}
}
