package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRetiredConfigurationNeverOpensCloudRuntimeOrModel(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			cloud := 0
			service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
				cloud++
				return RuntimeAccess{}, ErrUnavailable
			}, AgentSessionModels: agentModelBridgeFunc(func(context.Context, string, string, string, native.Model) (native.Model, func(), error) {
				cloud++
				return native.Model{}, nil, ErrUnavailable
			})})
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if explicit {
				ctx = executionenvironment.WithMachine(ctx, "machine-a")
			} else {
				if err := service.SetResourceGuard(&deniedResource{}); err != nil {
					t.Fatal(err)
				}
			}
			q := native.ConfigurationRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ProjectID: "project-1", RequestID: "probe", RuntimeID: "claude"}
			if result, err := service.ReadAgentSessionConfiguration(ctx, memberPrincipal(), q); result != nil || !errors.Is(err, ErrUnavailable) || cloud != 0 {
				t.Fatal("retired configuration entered cloud", result, err, cloud)
			}
		})
	}
}

func TestNativeConfigurationUsesOwnerGenerationAndClosesTransientModel(t *testing.T) {
	closed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q native.ConfigurationRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Model.APIKey != "scoped-only" || q.RuntimeGeneration != 7 || r.URL.Path != native.ConfigurationPath || r.Header.Get("X-Forwarded-User") != "user-1" {
			t.Error("probe authority was lost")
		}
		_ = json.NewEncoder(w).Encode(native.SessionConfiguration{Thinking: &native.ThinkingConfiguration{ConfigID: "effort", DefaultValue: "high"}})
	}))
	defer server.Close()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 7}}, nil
	}, AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, id string, model native.Model) (native.Model, func(), error) {
		if id != "probe" || model.APIKey != "owner-only" {
			t.Fatal("probe identity changed")
		}
		model.APIKey = "scoped-only"
		return model, func() { closed = true }, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	q := native.ConfigurationRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", RequestID: "probe", RuntimeID: "codex", Model: native.Model{APIKey: "owner-only"}}
	result, err := service.ReadAgentSessionConfiguration(t.Context(), memberPrincipal(), q)
	if err != nil || result.Thinking.ConfigID != "effort" || !closed {
		t.Fatal(result, err, closed)
	}
	q.WorkspaceID = "foreign"
	if _, err = service.ReadAgentSessionConfiguration(t.Context(), memberPrincipal(), q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}
func TestNativeConfigurationRejectsRedirectAndBoundedMalformedResponses(t *testing.T) {
	hits := 0
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, redirect.URL, strings.NewReader(`{}`))
	response, err := configurationHTTP(http.DefaultClient, request)
	if response != nil {
		_ = response.Body.Close()
	}
	if err == nil || hits != 0 {
		t.Fatal("configuration followed redirect", hits, err)
	}
	for _, body := range []string{`{"unknown":"private"}`, `{} {}`, strings.Repeat("x", (256<<10)+1)} {
		response := &http.Response{Body: io.NopCloser(strings.NewReader(body))}
		var result native.SessionConfiguration
		if err := decodeConfiguration(response, &result); !errors.Is(err, ErrUnavailable) {
			t.Fatal("invalid native response accepted:", err)
		}
	}
}
