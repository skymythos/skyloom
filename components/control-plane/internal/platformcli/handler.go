package platformcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

const maxRequestBytes = 512 << 10

// PrincipalResolver 实时解析调用令牌对应主体的最新活跃状态与工作区权限。
type PrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

// Config 定义控制面统一平台 CLI HTTP 处理器的依赖集合。
type Config struct {
	Signer             *Signer
	Principals         PrincipalResolver
	VerifyExecution    func(context.Context, Claims) error
	Knowledge          *knowledge.Service
	WorkspaceKnowledge *workspaceagent.KnowledgeTools
	QueryTools         *workspaceagent.QueryToolRegistry
	Projects           workspaceagent.ProjectToolResolver
	Memory             store.Store
	Logger             *slog.Logger
}

// Handler 处理来自 Sandbox 内 skymythos CLI 的内部认证请求。
type Handler struct {
	cfg Config
	mux *http.ServeMux
}

// New 构造平台 CLI 内部 HTTP 处理器；缺少令牌校验器或主体解析器时拒绝创建。
func New(cfg Config) (*Handler, error) {
	if cfg.Signer == nil || cfg.Principals == nil {
		return nil, ErrInvalidConfig
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	h := &Handler{cfg: cfg, mux: http.NewServeMux()}
	h.registerRoutes()
	return h, nil
}

// ServeHTTP 将请求分派到平台 CLI 的各个受控子命令端点。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) registerRoutes() {
	routes := map[string]func(http.ResponseWriter, *http.Request, Claims, iam.Principal){
		BasePath + "/knowledge/recall":         h.handleKnowledgeRecall,
		BasePath + "/knowledge/report":         h.handleKnowledgeReport,
		BasePath + "/knowledge/hook":           h.handleKnowledgeHook,
		BasePath + "/knowledge/bases/list":     h.handleKnowledgeBasesList,
		BasePath + "/knowledge/documents/list": h.handleKnowledgeDocumentsList,
		BasePath + "/knowledge/documents/get":  h.handleKnowledgeDocumentGet,
		BasePath + "/knowledge/documents/save": h.handleKnowledgeDocumentSave,
		BasePath + "/tasks/list":               h.handleTasksList,
		BasePath + "/projects/lookup":          h.handleProjectsLookup,
		BasePath + "/projects/repositories":    h.handleProjectsRepositories,
		BasePath + "/memory/ls":                h.handleMemoryList,
		BasePath + "/memory/read":              h.handleMemoryRead,
		BasePath + "/memory/search":            h.handleMemorySearch,
	}
	for path, fn := range routes {
		endpoint := path
		handler := fn
		h.mux.HandleFunc("POST "+endpoint, func(w http.ResponseWriter, r *http.Request) {
			h.serveAuthenticated(w, r, strings.TrimPrefix(endpoint, BasePath+"/"), handler)
		})
	}
}

func (h *Handler) serveAuthenticated(
	w http.ResponseWriter,
	r *http.Request,
	command string,
	fn func(http.ResponseWriter, *http.Request, Claims, iam.Principal),
) {
	started := time.Now()
	claims, principal, status, errCode := h.authenticate(r)
	if status != 0 {
		h.audit(r.Context(), claims, command, errCode, started)
		writeErrorJSON(w, status, errCode)
		return
	}
	ctx := iam.WithPrincipal(r.Context(), principal)
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	fn(rec, r.WithContext(ctx), claims, principal)
	outcome := "ok"
	if rec.status >= 400 {
		outcome = "error"
	}
	h.audit(r.Context(), claims, command, outcome, started)
}

func (h *Handler) authenticate(r *http.Request) (Claims, iam.Principal, int, string) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return Claims{}, iam.Principal{}, http.StatusUnauthorized, "unauthorized"
	}
	claims, err := h.cfg.Signer.Verify(token)
	if err != nil {
		return Claims{}, iam.Principal{}, http.StatusUnauthorized, "unauthorized"
	}
	principal, err := h.cfg.Principals.ResolveActivePrincipal(r.Context(), claims.SubjectID)
	if err != nil || principal.IsService() || !principal.CanAccessWorkspace(claims.WorkspaceID) {
		return claims, iam.Principal{}, http.StatusForbidden, "forbidden"
	}
	if h.cfg.VerifyExecution != nil {
		if err := h.cfg.VerifyExecution(r.Context(), claims); err != nil {
			return claims, iam.Principal{}, http.StatusForbidden, "execution_inactive"
		}
	}
	return claims, principal, 0, ""
}

func (h *Handler) audit(ctx context.Context, claims Claims, command, outcome string, started time.Time) {
	h.cfg.Logger.InfoContext(ctx, "platform.cli.call",
		"actor_user_id", claims.SubjectID,
		"workspace_id", claims.WorkspaceID,
		"scope_kind", claims.ScopeKind,
		"execution_id", claims.ExecutionID,
		"command", command,
		"outcome", outcome,
		"duration_ms", time.Since(started).Milliseconds(),
	)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return false
	}
	return dec.Decode(new(any)) == io.EOF
}

func decodeLenientOrEmptyJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
	if err != nil || len(body) > maxRequestBytes {
		return false
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return true
	}
	return json.Unmarshal([]byte(trimmed), dst) == nil
}

func executeRuntimeTool(
	ctx context.Context,
	tools []agentruntime.RuntimeTool,
	name string,
	claims Claims,
	scopeID string,
	args json.RawMessage,
) (json.RawMessage, int, string) {
	for _, tool := range tools {
		if tool.Definition().ProviderName() != name {
			continue
		}
		out, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{
			TurnID:      scopeID,
			WorkspaceID: claims.WorkspaceID,
			Name:        name,
			Arguments:   args,
		})
		if err != nil {
			return nil, mapToolErrorStatus(err), mapToolErrorCode(err)
		}
		return out, http.StatusOK, ""
	}
	return nil, http.StatusForbidden, "capability.unavailable"
}

func mapToolErrorStatus(err error) int {
	switch {
	case errors.Is(err, workspaceagent.ErrInvalid), errors.Is(err, workspaceagent.ErrInvalidQueryTool):
		return http.StatusBadRequest
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrQueryToolAuthorization):
		return http.StatusForbidden
	case errors.Is(err, workspaceagent.ErrAgentServerUnavailable), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func mapToolErrorCode(err error) string {
	switch {
	case errors.Is(err, workspaceagent.ErrInvalid), errors.Is(err, workspaceagent.ErrInvalidQueryTool):
		return "request.invalid"
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrQueryToolAuthorization):
		return "forbidden"
	case errors.Is(err, workspaceagent.ErrAgentServerUnavailable), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		return "service.unavailable"
	default:
		return "internal_error"
	}
}

func newTurnScope(claims Claims, principal iam.Principal) (workspaceagent.Turn, string) {
	scopeID := uuid.NewString()
	return workspaceagent.Turn{
		ID:          scopeID,
		UserID:      principal.SubjectID,
		WorkspaceID: claims.WorkspaceID,
	}, scopeID
}

func writeRawJSON(w http.ResponseWriter, status int, raw []byte) {
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "encode_failed")
		return
	}
	writeJSON(w, status, payload)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
}

func writeErrorJSON(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"status": "error", "code": code})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
