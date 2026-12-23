// Package previewticket 为已认证 Console 用户签发独立预览域的无状态短效票据，隔离主站 Cookie 与沙箱 DOM。
package previewticket

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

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
	PreviewBaseURL string
	ConsoleHost    string
	SigningKey     []byte
	TTL            time.Duration
	Now            func() time.Time
}

// Handler 负责校验用户登录态、阻断 envd:49983 与同源预览，并签发无状态预览票据。
type Handler struct {
	previewBase *url.URL
	consoleHost string
	signingKey  []byte
	ttl         time.Duration
	now         func() time.Time
}

// NewFromEnv 读取 FUSION_PREVIEW_BASE_URL、FUSION_CONSOLE_HOST 与 FUSION_PREVIEW_SIGNING_KEY 构造处理器；未配置时返回 nil。
func NewFromEnv() (*Handler, error) {
	baseRaw := strings.TrimSpace(os.Getenv("FUSION_PREVIEW_BASE_URL"))
	key := strings.TrimSpace(os.Getenv("FUSION_PREVIEW_SIGNING_KEY"))
	if baseRaw == "" || key == "" {
		return nil, nil
	}
	return New(Config{
		PreviewBaseURL: baseRaw,
		ConsoleHost:    strings.TrimSpace(os.Getenv("FUSION_CONSOLE_HOST")),
		SigningKey:     []byte(key),
	})
}

// New 构造独立预览域票据签发处理器。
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
		previewBase: parsed,
		consoleHost: previewtoken.NormalizeHostname(cfg.ConsoleHost),
		signingKey:  append([]byte(nil), cfg.SigningKey...),
		ttl:         ttl,
		now:         nowFn,
	}, nil
}

// ServeHTTP 处理 JSON 票据签发（POST /api/v1/preview-sessions）与浏览器重定向入口（GET /api/v1/preview-sessions/open）。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := authz.Principal(r.Context()); err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	switch {
	case r.URL.Path == SessionPath && r.Method == http.MethodPost:
		h.handleCreateSession(w, r)
	case r.URL.Path == OpenPath && r.Method == http.MethodGet:
		h.handleOpenRedirect(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "Unsupported method."})
	}
}

func (h *Handler) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SandboxID string `json:"sandboxId"`
		Port      int    `json:"port"`
	}
	if err := decode.JSONBody(r, &req, maxPreviewBodyLen); err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "Invalid preview session request."})
		return
	}
	previewURL, expiresAt, fault := h.mintPreviewURL(r, req.SandboxID, req.Port)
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

func (h *Handler) handleOpenRedirect(w http.ResponseWriter, r *http.Request) {
	sandboxID := strings.TrimSpace(r.URL.Query().Get("sandboxId"))
	port, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("port")))
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "Valid port query parameter is required."})
		return
	}
	previewURL, _, fault := h.mintPreviewURL(r, sandboxID, port)
	if fault != nil {
		response.Failure(w, r, *fault)
		return
	}
	http.Redirect(w, r, previewURL, http.StatusFound)
}

func (h *Handler) mintPreviewURL(r *http.Request, sandboxID string, port int) (string, time.Time, *response.Fault) {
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
