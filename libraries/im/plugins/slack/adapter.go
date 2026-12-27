// Package slack 只负责 Slack Events API 验真、规范化与 Web API 投递。
// 身份绑定、授权、路由和模型执行由宿主领域处理。
package slack

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/gorilla/websocket"
)

const (
	maxBody         = 256 * 1024
	defaultAPIBase  = "https://slack.com/api/"
	socketWriteWait = 10 * time.Second
)

type Adapter struct {
	cfg                    imgateway.AdapterConfig
	client                 *http.Client
	apiBase                string
	dial                   func(context.Context, string) (*websocket.Conn, error)
	allowCustomWSHost      bool
	now                    func() time.Time
	mu                     sync.Mutex
	sendMu                 sync.Mutex
	wsWriteMu              sync.Mutex
	started, closed, ready bool
	botUserID              string
	cancel                 context.CancelFunc
	conn                   *websocket.Conn
}

func Provider() imgateway.Provider {
	// Streaming 表示通过 chat.update 更新同一消息，非 Slack 原生 stream API。
	return imgateway.Provider{ID: "slack", Capabilities: imgateway.Capabilities{Threads: true, Actions: true, Streaming: true, Files: true, GroupMessages: imgateway.CoverageSubscribedMessages, MessageUpdates: true}, Open: func(c imgateway.AdapterConfig) (imgateway.Adapter, error) { return New(c) }}
}

func New(c imgateway.AdapterConfig) (*Adapter, error) {
	c.AppToken = strings.TrimSpace(c.AppToken)
	c.SigningSecret = strings.TrimSpace(c.SigningSecret)
	active, err := c.RoleIngress.Mode()
	if err != nil || c.Provider != "slack" || !validSlackConfig(c, active) {
		return nil, imgateway.ErrInvalid
	}
	return &Adapter{
		cfg:     c,
		now:     time.Now,
		apiBase: defaultAPIBase,
		client:  safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true),
		dial:    defaultDialWS,
	}, nil
}

func validSlackConfig(c imgateway.AdapterConfig, roleMode bool) bool {
	if !hasSlackBaseCredentials(c) {
		return false
	}
	if roleMode {
		return c.TenantID == c.RoleIngress.ExternalScope && c.Actions == nil
	}
	return c.TenantID != "" && c.AuthorizeDelivery != nil && c.RoleSetup == nil && c.RoleActions == nil
}

func hasSlackBaseCredentials(c imgateway.AdapterConfig) bool {
	if c.AppID == "" || c.BotToken == "" || c.HandleInbound == nil || c.BotReplies == nil {
		return false
	}
	if c.AppToken != "" && !strings.HasPrefix(c.AppToken, "xapp-") {
		return false
	}
	return c.SigningSecret != "" || strings.HasPrefix(c.AppToken, "xapp-")
}

func defaultDialWS(ctx context.Context, endpoint string) (*websocket.Conn, error) {
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, endpoint, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	return conn, err
}

func (a *Adapter) gate() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.ready && !a.closed }

// VerifyReady 在非长连接的单次主动发送前核验 Bot/App/安装身份。
func (a *Adapter) VerifyReady(ctx context.Context) error {
	if err := a.verifyIdentity(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || ctx.Err() != nil {
		return imgateway.ErrForbidden
	}
	a.ready = true
	return nil
}

// Start 仅在供应商重新证明 Bot/App/安装身份后开门，整个运行期阻塞；Stop 永久关闭实例。
func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return imgateway.ErrForbidden
	}
	if a.started {
		a.mu.Unlock()
		return imgateway.ErrConflict
	}
	run, cancel := context.WithCancel(ctx)
	a.started, a.cancel = true, cancel
	a.mu.Unlock()
	defer cancel()
	defer a.shutdownState()
	if err := a.verifyIdentity(run); err != nil {
		return err
	}
	if a.cfg.AppToken != "" {
		return a.runSocketMode(run)
	}
	return a.runWebhookMode(run)
}

func (a *Adapter) shutdownState() {
	a.mu.Lock()
	a.closed, a.ready = true, false
	conn := a.conn
	a.conn = nil
	a.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (a *Adapter) runWebhookMode(run context.Context) error {
	if err := a.markReady(run); err != nil {
		return err
	}
	if a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	<-run.Done()
	return nil
}

func (a *Adapter) markReady(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || ctx.Err() != nil {
		return imgateway.ErrForbidden
	}
	a.ready = true
	return nil
}

func (a *Adapter) Stop(context.Context) error {
	a.mu.Lock()
	a.closed, a.ready = true, false
	cancel, conn := a.cancel, a.conn
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	return nil
}

// api 不回显供应商 body/error，不跟随重定向，不重试可能已产生副作用的请求。
func (a *Adapter) api(ctx context.Context, method, path string, body []byte, out any) error {
	base := a.apiBase
	if base == "" {
		base = defaultAPIBase
	}
	r, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return imgateway.ErrInvalid
	}
	r.Header.Set("Authorization", "Bearer "+a.cfg.BotToken)
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := a.client.Do(r)
	if err != nil {
		return imgateway.ErrUnavailable
	}
	defer resp.Body.Close()
	raw, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode != http.StatusOK {
		return imgateway.ErrUnavailable
	}
	var status struct {
		OK bool `json:"ok"`
	}
	if json.Unmarshal(raw, &status) != nil || !status.OK || json.Unmarshal(raw, out) != nil {
		return imgateway.ErrUnavailable
	}
	return nil
}

func (a *Adapter) verifyIdentity(ctx context.Context) error {
	var auth struct {
		Team       string `json:"team_id"`
		User       string `json:"user_id"`
		Bot        string `json:"bot_id"`
		Enterprise bool   `json:"is_enterprise_install"`
	}
	if err := a.api(ctx, http.MethodPost, "auth.test", []byte(`{}`), &auth); err != nil {
		return err
	}
	if auth.Enterprise || auth.Team != a.cfg.TenantID || auth.Bot == "" || auth.User == "" {
		return imgateway.ErrForbidden
	}
	if !a.cfg.RoleIngress.IsZero() && auth.User != a.cfg.RoleIngress.ExternalBotID {
		return imgateway.ErrForbidden
	}
	var info struct {
		Bot struct {
			ID      string `json:"id"`
			App     string `json:"app_id"`
			User    string `json:"user_id"`
			Deleted bool   `json:"deleted"`
		} `json:"bot"`
	}
	if err := a.api(ctx, http.MethodGet, "bots.info?"+url.Values{"bot": {auth.Bot}}.Encode(), nil, &info); err != nil {
		return err
	}
	if info.Bot.Deleted || info.Bot.ID != auth.Bot || info.Bot.App != a.cfg.AppID || info.Bot.User != auth.User {
		return imgateway.ErrForbidden
	}
	a.mu.Lock()
	a.botUserID = auth.User
	a.mu.Unlock()
	return nil
}

func (a *Adapter) effectiveBotUserID() string {
	if !a.cfg.RoleIngress.IsZero() {
		return a.cfg.RoleIngress.ExternalBotID
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.botUserID
}

type envelope struct {
	Type           string `json:"type"`
	App            string `json:"api_app_id"`
	Team           string `json:"team_id"`
	EventID        string `json:"event_id"`
	Challenge      string `json:"challenge"`
	Authorizations []struct {
		Team       string `json:"team_id"`
		User       string `json:"user_id"`
		Bot        bool   `json:"is_bot"`
		Enterprise bool   `json:"is_enterprise_install"`
	} `json:"authorizations"`
	Event struct {
		Type        string `json:"type"`
		Subtype     string `json:"subtype"`
		User        string `json:"user"`
		Bot         string `json:"bot_id"`
		App         string `json:"app_id"`
		Channel     string `json:"channel"`
		ChannelType string `json:"channel_type"`
		Text        string `json:"text"`
		TS          string `json:"ts"`
		Thread      string `json:"thread_ts"`
		Files       []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Mimetype string `json:"mimetype"`
		} `json:"files"`
		Edited json.RawMessage `json:"edited"`
	} `json:"event"`
}

func (a *Adapter) validSignature(r *http.Request, body []byte) bool {
	if strings.TrimSpace(a.cfg.SigningSecret) == "" {
		return false
	}
	ts := r.Header.Get("X-Slack-Request-Timestamp")
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	delta := a.now().Unix() - n
	if delta < -300 || delta > 300 {
		return false
	}
	m := hmac.New(sha256.New, []byte(a.cfg.SigningSecret))
	m.Write([]byte("v0:" + ts + ":"))
	m.Write(body)
	return hmac.Equal([]byte("v0="+hex.EncodeToString(m.Sum(nil))), []byte(r.Header.Get("X-Slack-Signature")))
}

// ServeHTTP 只有验真并持久受理成功后返回 200；故障返回 503 让供应商重投稳定 event_id。
func (a *Adapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.gate() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	if !a.validSignature(r, body) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		a.serveSetupAction(w, r, body)
		return
	}
	challenge, isChallenge, status := a.handleEventPayload(r.Context(), body)
	if isChallenge {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"challenge": challenge})
		return
	}
	w.WriteHeader(status)
}

func (a *Adapter) handleEventPayload(ctx context.Context, body []byte) (string, bool, int) {
	var ev envelope
	if json.Unmarshal(body, &ev) != nil {
		return "", false, http.StatusBadRequest
	}
	if ev.Type == "url_verification" {
		if ev.Challenge == "" || len(ev.Challenge) > 1024 {
			return "", false, http.StatusBadRequest
		}
		return ev.Challenge, true, http.StatusOK
	}
	if !a.matchesReceiverAuthorization(ev) {
		return "", false, http.StatusForbidden
	}
	in, shouldHandle, status := a.normalizeEvent(ev)
	if !shouldHandle {
		return "", false, status
	}
	if !a.gate() || a.dispatchInbound(ctx, in) != nil {
		return "", false, http.StatusServiceUnavailable
	}
	return "", false, http.StatusOK
}

func (a *Adapter) matchesReceiverAuthorization(ev envelope) bool {
	if ev.Type != "event_callback" || ev.Team != a.cfg.TenantID || ev.App != a.cfg.AppID {
		return false
	}
	botID := a.effectiveBotUserID()
	for _, auth := range ev.Authorizations {
		if auth.Bot && !auth.Enterprise && auth.Team == a.cfg.TenantID && botID != "" && auth.User == botID {
			return true
		}
	}
	return false
}

type delivery struct {
	ReplyID  string                `json:"replyId"`
	Chat     string                `json:"chat"`
	TS       string                `json:"ts,omitempty"`
	Revision int64                 `json:"revision,omitempty"`
	Role     imgateway.RoleIngress `json:"role"`
	ReplyTo  string                `json:"replyTo,omitempty"`
	Threaded bool                  `json:"threaded"`
	ChatType imgateway.ChatType    `json:"chatType,omitempty"`
	Digest   string                `json:"digest"`
	Pending  bool                  `json:"pending,omitempty"`
}

func (a *Adapter) SendOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if !a.cfg.RoleIngress.IsZero() {
		return imgateway.ErrForbidden
	}
	return a.sendPlatformOutbox(ctx, outbox)
}

// SendBotReply 在网络请求前持久化 pending；超时或回执保存失败后不能安全重发。
// 相同版本及内容的成功回执可重放；较旧版本、不同路由或同版本不同内容被拒绝。
func (a *Adapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	if !reply.RoleIngress().IsZero() || !a.cfg.RoleIngress.IsZero() {
		if reply.RoleIngress() != a.cfg.RoleIngress {
			return imgateway.ErrForbidden
		}
	}
	if reply.Provider != "slack" || reply.TenantID != a.cfg.TenantID {
		return imgateway.ErrForbidden
	}
	if reply.ID == "" || reply.ChatID == "" || reply.Threaded && reply.ReplyTo == "" || reply.Setup != nil && (!reply.Setup.Valid() || reply.Interaction != nil || reply.View != nil) {
		return imgateway.ErrInvalid
	}
	if !a.cfg.RoleIngress.IsZero() && a.cfg.RoleActions == nil && reply.ScheduleProposal != nil {
		return imgateway.ErrForbidden
	}
	text, err := renderReply(reply)
	if err != nil || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 40000 {
		return imgateway.ErrInvalid
	}
	body := imgateway.SlackTextMessage(reply.ChatID, text)
	if blocks := renderReplyBlocks(reply); len(blocks) > 0 {
		body["blocks"] = blocks
	}
	return a.deliverSlackReply(ctx, reply, body)
}

func (a *Adapter) deliverSlackReply(ctx context.Context, reply imgateway.Reply, body map[string]any) error {
	content, _ := json.Marshal(body)
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	previous, err := validateDelivery(reply, digest)
	if err != nil {
		return err
	}
	if previous.ReplyID == reply.ID && previous.Revision == reply.Revision {
		return nil
	}
	method := applySlackReplyTarget(body, previous.TS, reply)
	checkpoint := delivery{ReplyID: reply.ID, Chat: reply.ChatID, TS: previous.TS, Revision: reply.Revision, Role: reply.RoleIngress(), ReplyTo: reply.ReplyTo, Threaded: reply.Threaded, ChatType: reply.ChatType, Digest: digest, Pending: true}
	if err := a.saveDelivery(ctx, reply, checkpoint); err != nil {
		return err
	}
	return a.postAndConfirmSlackReply(ctx, method, body, previous.TS, reply, checkpoint)
}

func applySlackReplyTarget(body map[string]any, prevTS string, reply imgateway.Reply) string {
	if prevTS != "" {
		body["ts"] = prevTS
		return "chat.update"
	}
	if reply.Threaded {
		body["thread_ts"] = reply.ReplyTo
	}
	return "chat.postMessage"
}

func (a *Adapter) postAndConfirmSlackReply(ctx context.Context, method string, body map[string]any, prevTS string, reply imgateway.Reply, checkpoint delivery) error {
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	raw, _ := json.Marshal(body)
	var receipt slackPostReceipt
	if err := a.api(ctx, http.MethodPost, method, raw, &receipt); err != nil {
		return err
	}
	if receipt.Channel != reply.ChatID || receipt.TS == "" || prevTS != "" && receipt.TS != prevTS {
		return imgateway.ErrUnavailable
	}
	checkpoint.TS, checkpoint.Pending = receipt.TS, false
	reply.ExternalMessageID = receipt.TS
	return a.saveDelivery(ctx, reply, checkpoint)
}
