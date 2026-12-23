// Package platformconfighttp exposes connector, gateway and governance
// Query/Command operations. It depends on domain ports and never imports the
// legacy JSON-RPC transport.
package platformconfighttp

import (
	"errors"
	"net/http"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const prefix = "/api/v1/"

type Handler struct{ config Config }

func New(config Config) *Handler { return &Handler{config: config} }

func (h *Handler) Paths() []string {
	paths := make([]string, 0, len(operationMethods))
	for path := range operationMethods {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

var operationMethods = map[string]string{
	prefix + "platform-custom-connector/delete":         http.MethodPost,
	prefix + "platform-custom-connector/list":           http.MethodGet,
	prefix + "platform-custom-connector/save":           http.MethodPost,
	prefix + "dependency-source-profile/save":           http.MethodPost,
	prefix + "developer-agent-cliprofiles/configure":    http.MethodPost,
	prefix + "developer-agent-cliprofiles/list":         http.MethodGet,
	prefix + "embedding-credential/delete":              http.MethodPost,
	prefix + "embedding-credential/set":                 http.MethodPost,
	prefix + "embedding-credential/status":              http.MethodGet,
	prefix + "embedding-gateway/discover-models":        http.MethodPost,
	prefix + "embedding-gateway/options":                http.MethodGet,
	prefix + "embedding-gateway/save-connection":        http.MethodPost,
	prefix + "embedding-gateway/get":                    http.MethodGet,
	prefix + "embedding-gateway/probe":                  http.MethodPost,
	prefix + "embedding-gateway/save":                   http.MethodPost,
	prefix + "enterprise-connector/activate":            http.MethodPost,
	prefix + "enterprise-connector/get":                 http.MethodGet,
	prefix + "enterprise-connector/message-status":      http.MethodGet,
	prefix + "enterprise-connector/save":                http.MethodPost,
	prefix + "enterprise-connector/verify-credentials":  http.MethodPost,
	prefix + "git-connector/list":                       http.MethodGet,
	prefix + "git-connector/save":                       http.MethodPost,
	prefix + "git-connector/oauth-config":               http.MethodGet,
	prefix + "git-connector/oauth-config-save":          http.MethodPost,
	prefix + "git-connector/oauth-begin":                http.MethodPost,
	prefix + "workspace-git-credential/delete":          http.MethodPost,
	prefix + "workspace-git-credential/set":             http.MethodPost,
	prefix + "workspace-git-credential/status":          http.MethodGet,
	prefix + "knowledge-runtime/configure":              http.MethodPost,
	prefix + "knowledge-runtime/get":                    http.MethodGet,
	prefix + "llm-agent-model/get":                      http.MethodGet,
	prefix + "llm-agent-model/select":                   http.MethodPost,
	prefix + "assistant-runtime-settings/get":           http.MethodGet,
	prefix + "assistant-runtime-settings/save":          http.MethodPost,
	prefix + "skybot-personal-runner-settings/get":      http.MethodGet,
	prefix + "skybot-personal-runner-settings/save":     http.MethodPost,
	prefix + "memory-distillation/get":                  http.MethodGet,
	prefix + "memory-distillation/save":                 http.MethodPost,
	prefix + "platform-llm-credential/delete":           http.MethodPost,
	prefix + "platform-llm-credential/set":              http.MethodPost,
	prefix + "platform-llm-credential/status":           http.MethodGet,
	prefix + "llm-gateway/discover-models":              http.MethodPost,
	prefix + "llm-gateway/key-management":               http.MethodGet,
	prefix + "llm-gateway/key-management/verify":        http.MethodPost,
	prefix + "llm-gateway/key-management/save":          http.MethodPost,
	prefix + "llm-gateway/get":                          http.MethodGet,
	prefix + "llm-gateway/delete":                       http.MethodPost,
	prefix + "llm-gateway/save":                         http.MethodPost,
	prefix + "platform-knowledge-model/list":            http.MethodGet,
	prefix + "platform-knowledge-model/save":            http.MethodPost,
	prefix + "sandbox-provider-definition/list":         http.MethodGet,
	prefix + "sandbox-provider-instance/list":           http.MethodGet,
	prefix + "sandbox-provider-instance/save":           http.MethodPost,
	prefix + "sandbox-runtime/get":                      http.MethodGet,
	prefix + "sandbox-runtime/save":                     http.MethodPost,
	prefix + "toolchain-release/publish":                http.MethodPost,
	prefix + "workspace-llmcredential/delete":           http.MethodPost,
	prefix + "workspace-llmcredential/set":              http.MethodPost,
	prefix + "workspace-llmcredential/status":           http.MethodGet,
	prefix + "custom-connector/list":                    http.MethodGet,
	prefix + "dependency-source-profile/list":           http.MethodGet,
	prefix + "enterprise-connector/connection-list":     http.MethodGet,
	prefix + "enterprise-connector/connection-revoke":   http.MethodPost,
	prefix + "enterprise-connector/content-grant-begin": http.MethodPost,
	prefix + "enterprise-connector/document-sync-url":   http.MethodPost,
	prefix + "experience/resource-list":                 http.MethodGet,
	prefix + "experience/resource-save":                 http.MethodPost,
	prefix + "git-connector/get-issue":                  http.MethodGet,
	prefix + "git-connector/list-available":             http.MethodGet,
	prefix + "git-connector/list-branches":              http.MethodGet,
	prefix + "git-connector/resolve-repository":         http.MethodGet,
	prefix + "git-connector/list-repositories":          http.MethodGet,
	prefix + "governance/connector-delete":              http.MethodPost,
	prefix + "governance/connector-list":                http.MethodGet,
	prefix + "governance/connector-save":                http.MethodPost,
	prefix + "governance/model-default-get":             http.MethodGet,
	prefix + "governance/model-default-select":          http.MethodPost,
	prefix + "governance/model-policy-list":             http.MethodGet,
	prefix + "governance/model-policy-save":             http.MethodPost,
	prefix + "model/list-available":                     http.MethodGet,
	prefix + "notification/list":                        http.MethodGet,
	prefix + "notification/read":                        http.MethodPost,
	prefix + "sandbox-runtime/options":                  http.MethodGet,
	prefix + "custom-connector/begin":                   http.MethodPost,
	prefix + "custom-connector/revoke":                  http.MethodPost,
	prefix + "custom-connector/status":                  http.MethodGet,
	prefix + "user-git-credential/delete":               http.MethodPost,
	prefix + "user-git-credential/status":               http.MethodGet,
	prefix + "user-llm-credential/status":               http.MethodGet,
	prefix + "toolchain-policy/get":                     http.MethodGet,
	prefix + "toolchain-policy/save":                    http.MethodPost,
}

var readOnlyPostOperations = map[string]struct{}{
	prefix + "embedding-gateway/discover-models":       {},
	prefix + "enterprise-connector/verify-credentials": {},
	prefix + "embedding-gateway/probe":                 {},
	prefix + "llm-gateway/discover-models":             {},
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, exists := operationMethods[r.URL.Path]
	if !exists {
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
		return
	}
	_, readOnlyPost := readOnlyPostOperations[r.URL.Path]
	if method == http.MethodPost && !readOnlyPost && strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.idempotency_key_required", Info: "Idempotency-Key is required for commands."})
		return
	}
	h.dispatch(w, r)
}

func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, prefix)
	switch {
	case strings.HasPrefix(path, "git-connector/oauth-"):
		h.gitOAuth(w, r, path)
	case strings.Contains(path, "custom-connector"):
		h.customConnector(w, r, path)
	case strings.HasPrefix(path, "workspace-git-credential/"):
		h.workspaceGit(w, r, path)
	case strings.HasPrefix(path, "git-connector/") || strings.Contains(path, "git-credential"):
		h.gitConnector(w, r, path)
	case strings.HasPrefix(path, "enterprise-connector/"):
		h.enterpriseConnector(w, r, path)
	case strings.Contains(path, "llm") || strings.Contains(path, "embedding-") || strings.HasPrefix(path, "model/") || strings.HasPrefix(path, "developer-agent-"):
		h.gateway(w, r, path)
	case strings.HasPrefix(path, "sandbox-") || strings.HasPrefix(path, "workspace-sandbox"):
		h.sandbox(w, r, path)
	case strings.Contains(path, "toolchain") || strings.HasPrefix(path, "dependency-source-profile/"):
		h.toolchain(w, r, path)
	case strings.HasPrefix(path, "knowledge-runtime/") || strings.HasPrefix(path, "platform-knowledge-model/"):
		h.knowledgeConfig(w, r, path)
	case strings.HasPrefix(path, "assistant-runtime-settings/"):
		h.assistantRuntimeSettings(w, r)
	case strings.HasPrefix(path, "skybot-personal-runner-settings/"):
		h.skybotPersonalSettings(w, r)
	case strings.HasPrefix(path, "memory-distillation/"):
		h.memoryDistillation(w, r, path)
	case strings.HasPrefix(path, "governance/model-default-"):
		h.workspaceDefault(w, r, path)
	case strings.HasPrefix(path, "experience/") || strings.HasPrefix(path, "governance/"):
		h.experience(w, r, path)
	case strings.HasPrefix(path, "notification/"):
		h.experience(w, r, path)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
	}
}

func (h *Handler) query(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, iam.Principal, bool) {
	values, err := decode.Query(r, spec)
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, iam.Principal{}, false
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return decode.Values{}, iam.Principal{}, false
	}
	return values, principal, true
}

func (h *Handler) platformQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, iam.Principal, bool) {
	values, err := decode.Query(r, spec)
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, iam.Principal{}, false
	}
	principal, err := authz.RequirePlatformOperator(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return decode.Values{}, iam.Principal{}, false
	}
	return values, principal, true
}

func (h *Handler) principal(w http.ResponseWriter, r *http.Request, platform bool) (iam.Principal, bool) {
	var principal iam.Principal
	var err error
	if platform {
		principal, err = authz.RequirePlatformOperator(r.Context())
	} else {
		principal, err = authz.Principal(r.Context())
	}
	if err != nil {
		h.authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}

func (h *Handler) json(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return false
	}
	return true
}

func (h *Handler) invalid(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "http.invalid_request", Info: "The request does not match the operation contract."})
}

func (h *Handler) unavailable(w http.ResponseWriter, r *http.Request, domain string) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: domain + ".unavailable", Info: "The requested service is unavailable."})
}

func (h *Handler) authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "Access is forbidden."})
}

func pageSlice[T any](values []T, page decode.Page) []T {
	start := (page.Page - 1) * page.Size
	if start >= len(values) {
		return []T{}
	}
	end := start + page.Size
	if end > len(values) {
		end = len(values)
	}
	return values[start:end]
}
