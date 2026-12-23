package integrations

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"io"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type MCPApprovalConsumer interface {
	ConsumeMCPApproval(context.Context, api.ManagedToolCall) (bool, error)
}

type LarkEnterpriseEnabledFunc func(context.Context) (bool, error)

func RegisterBuiltinMCPPolicyWithLark(mux *http.ServeMux, assets *assetlibrary.Service, token string, approvals MCPApprovalConsumer, larkEnabled LarkEnterpriseEnabledFunc) {
	if token != "" {
		mux.Handle("POST "+api.BuiltinPolicyPath, BuiltinMCPPolicyHandlerWithLark(assets, token, approvals, larkEnabled))
	}
}

func BuiltinMCPPolicyHandler(assets *assetlibrary.Service, token string, approvals MCPApprovalConsumer) http.Handler {
	return BuiltinMCPPolicyHandlerWithLark(assets, token, approvals, nil)
}

func BuiltinMCPPolicyHandlerWithLark(assets *assetlibrary.Service, token string, approvals MCPApprovalConsumer, larkEnabled LarkEnterpriseEnabledFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(token) < 32 || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		serveMCPPolicy(w, r, assets, approvals, larkEnabled)
	})
}

func serveMCPPolicy(w http.ResponseWriter, r *http.Request, assets *assetlibrary.Service, approvals MCPApprovalConsumer, larkEnabled LarkEnterpriseEnabledFunc) {
	if assets == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	request, ok := decodeBuiltinPolicyRequest(w, r)
	if !ok {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	policy, err := loadBuiltinPolicy(r.Context(), assets, request.AssetID, larkEnabled)
	if err != nil {
		http.Error(w, "unavailable", http.StatusForbidden)
		return
	}
	response := api.BuiltinPolicy{Builtin: policy.Builtin, Enabled: policy.Enabled, AllowedTools: policy.AllowedTools, DeniedTools: policy.DeniedTools}
	if call := request.ManagedCall; call != nil {
		if !call.Valid() {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		response.ManagedCallAllowed, err = authorizeManagedCall(r.Context(), policy, *call, approvals)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

func decodeBuiltinPolicyRequest(w http.ResponseWriter, r *http.Request) (api.BuiltinPolicyRequest, bool) {
	var request api.BuiltinPolicyRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&request) != nil || request.AssetID == "" || decoder.Decode(&extra) != io.EOF {
		return api.BuiltinPolicyRequest{}, false
	}
	return request, true
}

func loadBuiltinPolicy(ctx context.Context, assets *assetlibrary.Service, assetID string, larkEnabled LarkEnterpriseEnabledFunc) (assetlibrary.BuiltinMCPPolicy, error) {
	policy, err := assets.BuiltinMCPToolPolicy(ctx, assetID)
	if err != nil {
		return assetlibrary.BuiltinMCPPolicy{}, err
	}
	if assetID == OfficialMCPID("lark") && policy.Revision == 0 && larkEnabled != nil {
		if enabled, checkErr := larkEnabled(ctx); checkErr == nil {
			policy.Enabled = enabled
		}
	}
	return policy, nil
}

func authorizeManagedCall(ctx context.Context, policy assetlibrary.BuiltinMCPPolicy, call api.ManagedToolCall, approvals MCPApprovalConsumer) (bool, error) {
	switch policy.ManagedToolPolicy(call.ToolName) {
	case assetlibrary.MCPToolPolicyAllow:
		if !call.RequiresApproval {
			return true, nil
		}
	case assetlibrary.MCPToolPolicyAsk:
		call.RequiresApproval = true
	default:
		return false, nil
	}
	if approvals == nil {
		return false, nil
	}
	return approvals.ConsumeMCPApproval(ctx, call)
}
