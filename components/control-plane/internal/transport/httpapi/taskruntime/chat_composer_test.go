package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type composerChat struct {
	*chatFilesStub
	configuration      chat.NativeConfigurationRequest
	configurationReads int
	catalogRuntime     string
	catalogPrincipal   iam.Principal
	control            chat.QueueControlRequest
	err                error
}

func (s *composerChat) ReadNativeConfiguration(_ context.Context, _ iam.Principal, q chat.NativeConfigurationRequest) (*native.SessionConfiguration, error) {
	s.configuration = q
	s.configurationReads++
	return &native.SessionConfiguration{WorkModes: []native.WorkModeOption{{ID: "default", Name: "执行"}}, CurrentWorkMode: "default"}, s.err
}
func (s *composerChat) ListAvailableModels(_ context.Context, p iam.Principal, workspaceID string, conversationType chat.ConversationType, runtimeID string) (chat.AvailableModels, error) {
	s.catalogRuntime = runtimeID
	s.catalogPrincipal = p
	if workspaceID != "w" || conversationType != chat.ConversationTypeAgentSession {
		return chat.AvailableModels{}, chat.ErrInvalid
	}
	ref := chat.ModelRef{GatewayID: "gateway-a", Model: "reasoning"}
	return chat.AvailableModels{Models: []chat.AvailableModel{{ModelRef: ref, DisplayName: "Reasoning"}}, DefaultModelRef: &ref}, s.err
}
func (s *composerChat) ListManagedRoleModels(ctx context.Context, p iam.Principal, workspaceID string) (chat.AvailableModels, error) {
	return s.ListAvailableModels(ctx, p, workspaceID, chat.ConversationTypeAgentSession, "")
}
func (s *composerChat) ControlQueue(_ context.Context, _ iam.Principal, q chat.QueueControlRequest) (chat.ConversationDetail, error) {
	s.control = q
	return chat.ConversationDetail{}, s.err
}

func TestChatConfigurationCatalogDoesNotProbeNativeSession(t *testing.T) {
	for _, body := range []string{`{"workspaceId":"w","runtimeId":"pi"}`, `{"workspaceId":"w"}`} {
		s := &composerChat{chatFilesStub: &chatFilesStub{}}
		h := New(Services{Chat: s})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(body)))
		if w.Code != http.StatusOK || s.configurationReads != 0 || s.catalogPrincipal.SubjectID != "user-1" {
			t.Fatal(w.Code, w.Body.String(), s.configurationReads, s.catalogPrincipal)
		}
		var envelope struct {
			Data chatConfiguration `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if len(envelope.Data.AvailableModels.Models) != 1 || len(envelope.Data.Runtimes) == 0 || envelope.Data.SessionConfiguration != nil {
			t.Fatal(w.Body.String())
		}
		if strings.Contains(body, "pi") && s.catalogRuntime != "pi" {
			t.Fatal("runtime filter lost", s.catalogRuntime)
		}
	}
}

func TestChatConfigurationIncludesCatalogAndNativeConfiguration(t *testing.T) {
	s := &composerChat{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","conversationId":"c","runtimeId":"pi","modelRef":{"gatewayId":"g","model":"m"}}`)))
	if w.Code != http.StatusOK || s.configurationReads != 1 || s.configuration.ConversationID != "c" {
		t.Fatal(w.Code, w.Body.String(), s.configurationReads, s.configuration)
	}
	for _, key := range []string{`"availableModels":`, `"runtimes":`, `"workModes":`, `"currentWorkMode":"default"`, `"requiresTokenCapacities":true`} {
		if !strings.Contains(w.Body.String(), key) {
			t.Fatal("missing aggregated configuration", key, w.Body.String())
		}
	}
}

func TestChatConfigurationLocalDiscoveryDoesNotRequirePersonalModels(t *testing.T) {
	s := &composerChat{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","projectId":"p","runtimeId":"pi"}`))
	r = r.WithContext(executionenvironment.WithMachine(r.Context(), "machine-a"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || s.configurationReads != 1 || s.configuration.ProjectID != "p" || s.catalogPrincipal.SubjectID != "" {
		t.Fatal(w.Code, w.Body.String(), s.configurationReads, s.configuration, s.catalogPrincipal)
	}
	if !strings.Contains(w.Body.String(), `"availableModels":{"models":[]}`) {
		t.Fatal(w.Body.String())
	}
}

func TestChatConfigurationRejectsInvalidOrUnauthorizedCatalog(t *testing.T) {
	for _, body := range []string{`{"workspaceId":"other","runtimeId":"pi"}`, `{"workspaceId":"w","runtimeId":"unknown"}`, `{"workspaceId":"w","modelRef":{"gatewayId":"g","model":"m"}}`} {
		s := &composerChat{chatFilesStub: &chatFilesStub{}}
		h := New(Services{Chat: s})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(body)))
		if w.Code < 400 || s.configurationReads != 0 {
			t.Fatal(w.Code, w.Body.String(), s.configurationReads)
		}
	}
}

func TestChatComposerHTTPKeepsModelAndQueueScope(t *testing.T) {
	s := &composerChat{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	for _, q := range []struct{ path, body string }{{"/api/v1/chat/configuration", `{"workspaceId":"w","projectId":"p","runtimeId":"claude","modelRef":{"gatewayId":"g","model":"m"}}`}, {"/api/v1/chat/queue/control", `{"workspaceId":"w","conversationId":"c","action":"begin_edit","turnId":"queued","expectedQueueRevision":4,"expectedRevision":2}`}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, q.path, []byte(q.body)))
		if w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if s.configuration.ProjectID != "p" || s.configuration.ModelRef.GatewayID != "g" || s.control.ExpectedQueueRevision != 4 || s.control.ExpectedRevision != 2 {
		t.Fatal(s.configuration, s.control)
	}
	for _, err := range []error{chat.ErrConflict, errors.New("owner-secret /private/home")} {
		s.err = err
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","runtimeId":"pi"}`)))
		if w.Code < 400 || strings.Contains(w.Body.String(), "owner-secret") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, service := range []ChatService{&chatFilesStub{}, nil} {
		h = New(Services{Chat: service})
		for _, path := range []string{"/api/v1/chat/configuration", "/api/v1/chat/queue/control"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, authenticatedRequest(http.MethodPost, path, []byte(`{"workspaceId":"w"}`)))
			if w.Code < 400 {
				t.Fatal("missing capability accepted", w.Code)
			}
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{`)))
	if w.Code != http.StatusBadRequest {
		t.Fatal(w.Code)
	}
}
