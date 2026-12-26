// Package previewticket 为已认证 Console 用户签发独立预览域的无状态短效票据，隔离主站 Cookie 与沙箱 DOM。
package previewticket

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/previewtoken"
)

const (
	// SessionPath 签发独立预览域跳转 URL（JSON POST）。
	SessionPath = "/api/v1/preview-sessions"
	// OpenPath 由已登录浏览器直接访问并 302 跳转至独立预览域换取 HttpOnly Cookie。
	OpenPath          = "/api/v1/preview-sessions/open"
	defaultTicketTTL  = 30 * time.Minute
	maxPreviewBodyLen = 16 << 10
)

// Config 配置独立预览域基址与无状态票据签名密钥。
type Config struct {
	PreviewBaseURL   string
	ConsoleHost      string
	SigningKey       []byte
	TTL              time.Duration
	Now              func() time.Time
	AuthorizeSandbox func(ctx context.Context, principal iam.Principal, sandboxID string) error
}

// Handler 负责校验用户登录态、阻断 envd:49983 与同源预览，并签发无状态预览票据。
type Handler struct {
	previewBase      *url.URL
	consoleHost      string
	signingKey       []byte
	ttl              time.Duration
	now              func() time.Time
	authorizeSandbox func(ctx context.Context, principal iam.Principal, sandboxID string) error
}

func ConfigFromEnv() (Config, bool) {
	baseRaw := strings.TrimSpace(os.Getenv("FUSION_PREVIEW_BASE_URL"))
	key := strings.TrimSpace(os.Getenv("FUSION_PREVIEW_SIGNING_KEY"))
	if baseRaw == "" || key == "" {
		return Config{}, false
	}
	return Config{
		PreviewBaseURL: baseRaw,
		ConsoleHost:    strings.TrimSpace(os.Getenv("FUSION_CONSOLE_HOST")),
		SigningKey:     []byte(key),
	}, true
}

func New(cfg Config) (*Handler, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(cfg.PreviewBaseURL), "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("previewticket: invalid preview base URL")
	}
	if len(cfg.SigningKey) < 32 {
		return nil, errors.New("previewticket: signing key must be at least 32 bytes")
	}
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = defaultTicketTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Handler{
		previewBase:      parsed,
		consoleHost:      previewtoken.NormalizeHostname(cfg.ConsoleHost),
		signingKey:       append([]byte(nil), cfg.SigningKey...),
		ttl:              ttl,
		now:              nowFn,
		authorizeSandbox: cfg.AuthorizeSandbox,
	}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	principal, err := authz.Principal(r.Context())
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	switch {
	case r.URL.Path == SessionPath && r.Method == http.MethodPost:
		h.handleCreateSession(w, r, principal)
	case r.URL.Path == OpenPath && r.Method == http.MethodGet:
		h.handleOpenRedirect(w, r, principal)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "Unsupported method."})
	}
}

func (h *Handler) handleCreateSession(w http.ResponseWriter, r *http.Request, principal iam.Principal) {
	var req struct {
		SandboxID string `json:"sandboxId"`
		Port      int    `json:"port"`
	}
	if err := decode.JSONBody(r, &req, maxPreviewBodyLen); err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "Invalid preview session request."})
		return
	}
	previewURL, expiresAt, fault := h.mintPreviewURL(r, principal, req.SandboxID, req.Port)
	if fault != nil {
		response.Failure(w, r, *fault)
		return
	}
	type previewSessionResponse struct {
		SandboxID  string `json:"sandboxId"`
		Port       int    `json:"port"`
		PreviewURL string `json:"previewUrl"`
		ExpiresAt  string `json:"expiresAt"`
	}
	response.OK(w, r, previewSessionResponse{
		SandboxID:  strings.TrimSpace(req.SandboxID),
		Port:       req.Port,
		PreviewURL: previewURL,
		ExpiresAt:  expiresAt.UTC().Format(time.RFC3339),
	})
}

func (h *Handler) handleOpenRedirect(w http.ResponseWriter, r *http.Request, principal iam.Principal) {
	sandboxID := strings.TrimSpace(r.URL.Query().Get("sandboxId"))
	port, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("port")))
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "Valid port query parameter is required."})
		return
	}
	previewURL, _, fault := h.mintPreviewURL(r, principal, sandboxID, port)
	if fault != nil {
		response.Failure(w, r, *fault)
		return
	}
	http.Redirect(w, r, previewURL, http.StatusFound)
}

func (h *Handler) mintPreviewURL(r *http.Request, principal iam.Principal, sandboxID string, port int) (string, time.Time, *response.Fault) {
	sbID := strings.TrimSpace(sandboxID)
	if sbID == "" || strings.ContainsAny(sbID, "/\\?# ") {
		return "", time.Time{}, &response.Fault{Status: http.StatusBadRequest, Code: "preview.invalid_sandbox", Info: "Valid sandboxId is required."}
	}
	consoleHost := h.consoleHost
	if consoleHost == "" {
		consoleHost = previewtoken.NormalizeHostname(r.Host)
	}
	if err := previewtoken.CheckTarget(consoleHost, h.previewBase.Host, port); err != nil {
		return "", time.Time{}, &response.Fault{Status: http.StatusForbidden, Code: "preview.target_forbidden", Info: err.Error()}
	}
	if h.authorizeSandbox == nil {
		return "", time.Time{}, &response.Fault{Status: http.StatusForbidden, Code: "preview.sandbox_forbidden", Info: "Sandbox preview access is forbidden."}
	}
	if err := h.authorizeSandbox(r.Context(), principal, sbID); err != nil {
		return "", time.Time{}, &response.Fault{Status: http.StatusForbidden, Code: "preview.sandbox_forbidden", Info: "Sandbox preview access is forbidden."}
	}
	expiresAt := h.now().UTC().Add(h.ttl)
	tok, err := previewtoken.Sign(h.signingKey, sbID, port, expiresAt)
	if err != nil {
		return "", time.Time{}, &response.Fault{Status: http.StatusForbidden, Code: "preview.ticket_denied", Info: "Cannot sign preview ticket."}
	}
	target := fmt.Sprintf("%s/preview/%s/%d/?%s=%s",
		strings.TrimRight(h.previewBase.String(), "/"),
		url.PathEscape(sbID), port,
		previewtoken.TicketQueryParam, url.QueryEscape(tok),
	)
	return target, expiresAt, nil
}
