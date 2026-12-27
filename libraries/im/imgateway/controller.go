package imgateway

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Channel states reported by Controller.Status. They are the contract of the
// enterpriseConnectorMessageStatus query.
const (
	StateDisabled                 = "disabled"
	StateConnecting               = "connecting"
	StateConnected                = "connected"
	StateReconnecting             = "reconnecting"
	StateDisconnected             = "disconnected"
	StateConnectionFailed         = "connection_failed"
	StateConfigurationUnavailable = "configuration_unavailable"
)

// ChannelConfig is the desired long connection: which provider application
// and tenant to hold, and the configuration revision it was read from. A
// zero Enabled means no channel is wanted.
type ChannelConfig struct {
	OrganizationID string
	Provider       string
	TenantID       string
	AppID          string
	AppSecret      string
	Domain         string
	Revision       uint64
	Enabled        bool
	// 平台 Bot 专属凭据（保持纯 string 以支持 == 比较）：Slack 使用 BotToken/AppToken/SigningSecret，
	// 企微智能机器人使用 BotID/BotSecret，钉钉可选使用 RobotCode。
	BotToken      string
	SigningSecret string
	AppToken      string
	BotID         string
	BotSecret     string
	RobotCode     string
	// RoleIngress 是角色 Bot 连接的冻结身份，零值表示组织平台 Bot。它只含字符串
	// 和整数，保证 ChannelConfig 仍可用 == 比较；任一字段变化（例如代次）都会替换
	// 会话。部分字段缺失时 Reconcile 拒绝启动。
	RoleIngress RoleIngress
}

// ConfigSource reads the desired channel from the configuration authority
// (the enterprise connector service backed by Postgres). It is consulted on
// every reconcile so a saved configuration change replaces the session.
type ConfigSource interface {
	ResolveChannel(context.Context) (ChannelConfig, error)
}

// ManagedSession owns one long connection together with its delivery and
// relay goroutines. Close must return only after every goroutine stopped.
type ManagedSession interface{ Close() }

// SessionFactory starts a session for a config. The report callback receives
// state transitions from the SDK (connected, reconnecting, ...) and optional
// diagnostics that are sanitized before they become visible.
type SessionFactory func(ctx context.Context, config ChannelConfig, report func(state string, err error)) (ManagedSession, error)

// ChannelStatus is the observable state of the in-process controller. Only
// this replica's connection is described: a multi-replica deployment needs a
// leader lock before the status can be trusted across pods.
type ChannelStatus struct {
	Provider  string    `json:"provider"`
	Revision  uint64    `json:"revision"`
	State     string    `json:"state"`
	LastError string    `json:"lastError,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Controller reconciles the desired ChannelConfig with one running session.
// Reconcile is serialized by Run; Status and Close are safe from any
// goroutine.
type Controller struct {
	source  ConfigSource
	factory SessionFactory
	retry   time.Duration
	now     func() time.Time

	mu         sync.Mutex
	current    ChannelConfig
	session    ManagedSession
	generation uint64
	status     ChannelStatus
	retryAfter time.Time
}

func NewController(source ConfigSource, factory SessionFactory) (*Controller, error) {
	if source == nil || factory == nil {
		return nil, ErrInvalid
	}
	now := func() time.Time { return time.Now().UTC() }
	return &Controller{source: source, factory: factory, retry: 15 * time.Second, now: now, status: ChannelStatus{State: StateDisabled, UpdatedAt: now()}}, nil
}

// Run reconciles immediately, then on every tick and on every kick. It stops
// the running session when ctx ends.
func (c *Controller) Run(ctx context.Context, interval time.Duration, kick <-chan struct{}) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	defer c.Close()
	for {
		c.Reconcile(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-kick:
		}
	}
}

// Reconcile reads the desired config and starts, replaces or stops the
// session. A read failure stops the session: stale credentials must not
// keep a connection alive after the authority became unreadable.
func (c *Controller) Reconcile(ctx context.Context) {
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	config, err := c.source.ResolveChannel(readCtx)
	cancel()
	if err != nil {
		c.stop(StateConfigurationUnavailable, err)
		return
	}
	if !config.Enabled {
		c.stop(StateDisabled, nil)
		return
	}
	// 角色配置不完整时必须停在配置不可用，不能当作旧的平台 Bot 配置启动。
	if _, err := config.RoleIngress.Mode(); err != nil {
		c.stop(StateConfigurationUnavailable, err)
		return
	}
	if c.unchanged(config) {
		return
	}
	c.stop(StateConnecting, nil)
	c.mu.Lock()
	c.current = config
	c.generation++
	generation := c.generation
	c.status = ChannelStatus{Provider: config.Provider, Revision: config.Revision, State: StateConnecting, UpdatedAt: c.now()}
	c.mu.Unlock()
	session, err := c.factory(ctx, config, func(state string, reportErr error) { c.report(generation, state, reportErr) })
	if err != nil {
		c.report(generation, StateConnectionFailed, err)
		return
	}
	c.mu.Lock()
	if c.generation == generation {
		c.session = session
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	// Close raced with the factory: the session belongs to a superseded
	// generation and must not outlive it.
	session.Close()
}

func (c *Controller) unchanged(config ChannelConfig) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != config {
		return false
	}
	if c.status.State == StateConnectionFailed {
		return c.now().Before(c.retryAfter)
	}
	return c.session != nil
}

func (c *Controller) report(generation uint64, state string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.generation {
		return
	}
	c.status.State, c.status.UpdatedAt = state, c.now()
	c.status.LastError = SanitizeChannelError(err)
	if state == StateConnectionFailed {
		c.retryAfter = c.now().Add(c.retry)
	}
}

// stop closes the running session (outside the lock) and records the state.
func (c *Controller) stop(state string, err error) {
	c.mu.Lock()
	session := c.session
	c.session, c.current = nil, ChannelConfig{}
	c.generation++
	c.status = ChannelStatus{State: state, UpdatedAt: c.now(), LastError: SanitizeChannelError(err)}
	c.mu.Unlock()
	if session != nil {
		session.Close()
	}
}

func (c *Controller) Status() ChannelStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Current returns the config of the running (or connecting) session.
func (c *Controller) Current() (ChannelConfig, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current, c.current.Enabled
}

func (c *Controller) Close() { c.stop(StateDisabled, nil) }

const (
	sanitizedDiagnosticLimit = 200
	withheldDiagnostic       = "provider error (details withheld)"
)

var (
	diagnosticSecretMarkers = []string{"app_secret", "secret", "token", "authorization"}

	// 隐藏整条敏感赋值诊断，避免引号、转义或截断值绕过脱敏。
	sensitiveDiagnosticAssignment = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|client[_-]?secret|access[_-]?token|session[_-]?token|password|passwd|pwd|signature|credentials?)\b["']?\s*[=:]`)
)

// SanitizeChannelError keeps a short, single-line diagnostic. Error text from
// the SDK may embed request URLs, query parameters or tokens, so it removes
// URL userinfo and sensitive query parameters, withholds sensitive assignments,
// drops known secret markers and cuts the result on a UTF-8 boundary. The
// bounded redaction covers the listed credential shapes; it is not a proof
// that every provider error string is credential-free.
func SanitizeChannelError(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if index := strings.IndexAny(text, "\r\n"); index >= 0 {
		text = strings.TrimSpace(text[:index])
	}
	lower := strings.ToLower(text)
	for _, marker := range diagnosticSecretMarkers {
		if strings.Contains(lower, marker) {
			return withheldDiagnostic
		}
	}
	text = redactDiagnosticURLs(text)
	if sensitiveDiagnosticAssignment.MatchString(text) {
		return withheldDiagnostic
	}
	text = truncateDiagnostic(text, sanitizedDiagnosticLimit)
	if text == "" {
		return "unknown error"
	}
	return text
}

// redactDiagnosticURLs rewrites every URL-like token in text: userinfo is
// removed and sensitive query parameters are dropped. The scan is bounded to
// the token shapes seen in provider errors, not a general URL parser.
func redactDiagnosticURLs(text string) string {
	var out strings.Builder
	for len(text) > 0 {
		index := strings.Index(text, "://")
		if index < 0 {
			out.WriteString(text)
			break
		}
		start := index
		for start > 0 && isSchemeByte(text[start-1]) {
			start--
		}
		if start == index || !isSchemeStart(text[start]) {
			out.WriteString(text[:index+3])
			text = text[index+3:]
			continue
		}
		end := index + 3
		for end < len(text) && !isURLBoundary(text[end]) {
			end++
		}
		out.WriteString(text[:start])
		out.WriteString(redactDiagnosticURL(text[start:end]))
		text = text[end:]
	}
	return out.String()
}

func isSchemeStart(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isSchemeByte(b byte) bool {
	return isSchemeStart(b) || b >= '0' && b <= '9' || b == '+' || b == '-' || b == '.'
}

func isURLBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', '<', '>', '`', '|':
		return true
	default:
		return false
	}
}

func redactDiagnosticURL(raw string) string {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return raw
	}
	authority, suffix := rest, ""
	if index := strings.IndexAny(rest, "/?#"); index >= 0 {
		authority, suffix = rest[:index], rest[index:]
	}
	// Userinfo is the credential-bearing part of the authority.
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	// Fragments are dropped: tokens are commonly copied there.
	suffix, _, _ = strings.Cut(suffix, "#")
	path, query, _ := strings.Cut(suffix, "?")
	query = filterDiagnosticQuery(query)
	if query == "" {
		return scheme + "://" + authority + path
	}
	return scheme + "://" + authority + path + "?" + query
}

func filterDiagnosticQuery(query string) string {
	if query == "" {
		return ""
	}
	parts := strings.Split(query, "&")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		key, _, _ := strings.Cut(part, "=")
		if isSensitiveDiagnosticKey(key) {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "&")
}

func isSensitiveDiagnosticKey(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	if decoded, err := url.QueryUnescape(key); err == nil {
		key = strings.ToLower(decoded)
	}
	key = strings.NewReplacer("_", "", "-", "", ".", "").Replace(key)
	switch key {
	case "apikey", "accesskey", "secretkey", "privatekey", "clientsecret", "appsecret",
		"accesstoken", "sessiontoken", "token", "authorization", "auth", "password",
		"passwd", "pwd", "signature", "sign", "credential", "credentials", "cookie":
		return true
	default:
		return false
	}
}

// truncateDiagnostic enforces the byte limit without splitting a UTF-8 rune and
// replaces other control characters so the result stays one line.
func truncateDiagnostic(text string, limit int) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, text)
	if len(text) <= limit {
		return text
	}
	cut := 0
	for cut < len(text) {
		_, size := utf8.DecodeRuneInString(text[cut:])
		if cut+size > limit {
			break
		}
		cut += size
	}
	return strings.TrimRight(text[:cut], " ")
}
