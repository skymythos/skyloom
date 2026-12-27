package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestEnterpriseIMBuiltinDiscoverAndCall(t *testing.T) {
	t.Parallel()
	const mgmtToken = "0123456789abcdef0123456789abcdef"
	var calledPath string
	var gotReq api.BuiltinIMRequest
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+mgmtToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case api.BuiltinPolicyPath:
			_ = json.NewEncoder(w).Encode(api.BuiltinPolicy{Builtin: true, Enabled: true, AllowedTools: nil})
		case api.BuiltinEnterpriseIMPath:
			calledPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&gotReq)
			_ = json.NewEncoder(w).Encode(api.BuiltinIMResponse{OK: true, Text: `{"nodes":[]}`})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cp.Close()

	svc, err := New(Config{
		Store:           storage.NewMemory(),
		ManagementToken: mgmtToken,
		BuiltinURL:      cp.URL + api.BuiltinPolicyPath,
		SigningKey:      []byte("fedcba9876543210fedcba9876543210"),
		BaseURL:         "https://gateway.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	for provider, toolName := range map[string]string{
		"slack":    api.ToolSlackListFiles,
		"dingtalk": api.ToolDingTalkListWorkspaces,
		"wecom":    api.ToolWeComListSpaces,
	} {
		t.Run(provider, func(t *testing.T) {
			req := api.BindingRequest{
				OwnerUserID: "u-1", WorkspaceID: "ws-1", EnvironmentID: "default", AssetID: "asset-" + provider, Version: "1.0.0",
				Source: api.Source{Type: "remote_mcp", URL: api.BuiltinEnterpriseIMURL(provider), Transport: "streamable-http", Auth: api.Authentication{Type: api.AuthTypeBuiltinEnterpriseIM}},
			}
			disc, err := svc.Discover(t.Context(), req)
			if err != nil || len(disc.Tools) != 3 || disc.AuthStatus != "not_required" {
				t.Fatalf("discover=%+v err=%v", disc, err)
			}
			res, err := svc.call(t.Context(), disc.ConnectionID, toolName, json.RawMessage(`{}`))
			if err != nil || res.IsError || calledPath != api.BuiltinEnterpriseIMPath || gotReq.Provider != provider {
				t.Fatalf("call res=%+v path=%q req=%+v err=%v", res, calledPath, gotReq, err)
			}
		})
	}
}
