package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func validLocalSessionTools() native.SessionTools {
	return native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolPresentUI}, Authorization: native.MCPServer{
		Name: native.SessionToolsAuthorizationServerName, URL: "https://platform.example/session/lease",
		Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test-lease"}},
	}}
}

// 协商失败不能被当作旧版本；只有确定的不支持才能保留旧远端目录。
func TestSessionToolNegotiationKeepsGenerationAndFailureSemantics(t *testing.T) {
	tests := []struct {
		name, data, businessError string
		transportError            bool
		version                   int
		failed                    bool
	}{
		{name: "v1", data: `{"versions":[1],"runtimeGeneration":7}`, version: 1},
		{name: "highest supported", data: `{"versions":[1,2,3],"runtimeGeneration":7}`, version: 3},
		{name: "v2", data: `{"versions":[2],"runtimeGeneration":7}`, version: 2},
		{name: "legacy runner", businessError: "invalid"},
		{name: "future only", data: `{"versions":[5],"runtimeGeneration":7}`},
		{name: "explicit none", data: `{"versions":[],"runtimeGeneration":7}`},
		{name: "duplicate", data: `{"versions":[1,1],"runtimeGeneration":7}`, failed: true},
		{name: "invalid version", data: `{"versions":[0],"runtimeGeneration":7}`, failed: true},
		{name: "wrong generation", data: `{"versions":[1],"runtimeGeneration":8}`, failed: true},
		{name: "missing versions", data: `{"runtimeGeneration":7}`, failed: true},
		{name: "malformed response", data: `{`, failed: true},
		{name: "revoked", businessError: "forbidden", failed: true},
		{name: "transport failure", transportError: true, failed: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			call := func(ctx context.Context, q api.Request) (api.Response, error) {
				if q.Operation != api.OperationSessionToolsCapabilities || q.WorkspaceID != "workspace" {
					t.Fatal("capability probe left its authorized workspace")
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("capability probe has no network deadline")
				}
				if test.transportError {
					return api.Response{}, errors.New("connection lost")
				}
				return api.Response{Data: json.RawMessage(test.data), Error: test.businessError}, nil
			}
			got, err := selectLocalSessionToolsVersion(t.Context(), &native.RunRequest{WorkspaceID: "workspace", RuntimeGeneration: 7}, call)
			if got != test.version || errors.Is(err, ErrUnavailable) != test.failed {
				t.Fatalf("version=%v error=%v", got, err)
			}
		})
	}
}

func TestSessionToolGrantIsNotIssuedForLegacyRunner(t *testing.T) {
	client := &AgentConversationClient{Capabilities: func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.MCPServer, string, func(), error) {
		return nil, "", func() {}, nil
	}, LocalSessionTools: func(context.Context, iam.Principal, native.RunRequest, api.Accept, int) (native.SessionTools, func(), error) {
		t.Fatal("legacy runner must not receive an unusable local grant")
		return native.SessionTools{}, nil, nil
	}}
	request := native.RunRequest{WorkspaceID: "workspace", RuntimeGeneration: 7}
	closeTools, err := client.prepareLocalSessionTools(t.Context(), memberPrincipal(), &request, api.Accept{}, func(context.Context, api.Request) (api.Response, error) {
		return api.Response{Error: "invalid"}, nil
	})
	if err != nil || closeTools == nil || request.SessionTools != nil {
		t.Fatal("legacy runner lost its remote tool fallback")
	}
	closeTools()
}

func TestSessionToolGrantCleanupRejectsInvalidProviderResult(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "invalid"}[invalid], func(t *testing.T) {
			closed := false
			client := &AgentConversationClient{Capabilities: func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.MCPServer, string, func(), error) {
				return nil, "", func() {}, nil
			}, LocalSessionTools: func(context.Context, iam.Principal, native.RunRequest, api.Accept, int) (native.SessionTools, func(), error) {
				grant := validLocalSessionTools()
				if invalid {
					grant.Tools = append(grant.Tools, "arbitrary_tool__v1")
				}
				return grant, func() { closed = true }, nil
			}}
			request := native.RunRequest{WorkspaceID: "workspace", RuntimeGeneration: 7}
			closeTools, err := client.prepareLocalSessionTools(t.Context(), memberPrincipal(), &request, api.Accept{}, func(context.Context, api.Request) (api.Response, error) {
				return api.Response{Data: json.RawMessage(`{"versions":[1],"runtimeGeneration":7}`)}, nil
			})
			if invalid {
				if !errors.Is(err, ErrUnavailable) || !closed || request.SessionTools != nil {
					t.Fatal("invalid local grant was retained")
				}
				return
			}
			if err != nil || closed || !native.ValidSessionTools(request.SessionTools) {
				t.Fatal("valid local grant was not installed")
			}
			closeTools()
			if !closed {
				t.Fatal("grant close did not release authorization endpoint")
			}
		})
	}
}

func TestSessionToolGrantMustMatchNegotiatedVersion(t *testing.T) {
	closed := false
	client := &AgentConversationClient{
		Capabilities: func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.MCPServer, string, func(), error) {
			return nil, "", func() {}, nil
		},
		LocalSessionTools: func(_ context.Context, _ iam.Principal, _ native.RunRequest, _ api.Accept, version int) (native.SessionTools, func(), error) {
			if version != native.SessionToolsProjectVersion {
				t.Fatalf("wrong negotiated version: %d", version)
			}
			return validLocalSessionTools(), func() { closed = true }, nil
		},
	}
	request := native.RunRequest{WorkspaceID: "workspace", RuntimeGeneration: 7}
	_, err := client.prepareLocalSessionTools(t.Context(), memberPrincipal(), &request, api.Accept{}, func(context.Context, api.Request) (api.Response, error) {
		return api.Response{Data: json.RawMessage(`{"versions":[1,2],"runtimeGeneration":7}`)}, nil
	})
	if !errors.Is(err, ErrUnavailable) || !closed || request.SessionTools != nil {
		t.Fatal("mismatched grant was accepted")
	}
}

func TestBrowserSessionVersionNegotiation(t *testing.T) {
	version, err := selectSupportedSessionVersion([]int{native.SessionToolsVersion, native.SessionToolsDispatchVersion, native.SessionToolsBrowserVersion})
	if err != nil || version != native.SessionToolsBrowserVersion {
		t.Fatalf("version=%d error=%v", version, err)
	}
	version, err = selectSupportedSessionVersion([]int{native.SessionToolsVersion, native.SessionToolsDispatchVersion})
	if err != nil || version != native.SessionToolsDispatchVersion {
		t.Fatalf("legacy version=%d error=%v", version, err)
	}
}
