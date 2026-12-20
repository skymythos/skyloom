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

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const maxBody = 256 * 1024

type Adapter struct {
	cfg                    imgateway.AdapterConfig
	client                 *http.Client
	now                    func() time.Time
	mu                     sync.Mutex
	sendMu                 sync.Mutex
	started, closed, ready bool
	cancel                 context.CancelFunc
}

func Provider() imgateway.Provider {
	// Streaming 表示通过 chat.update 更新同一消息，非 Slack 原生 stream API。
	return imgateway.Provider{ID: "slack", Capabilities: imgateway.Capabilities{Threads: true, Actions: true, Streaming: true, Files: true, GroupMessages: imgateway.CoverageSubscribedMessages, MessageUpdates: true}, Open: func(c imgateway.AdapterConfig) (imgateway.Adapter, error) { return New(c) }}
}

func New(c imgateway.AdapterConfig) (*Adapter, error) {
	active, err := c.RoleIngress.Mode()
	if err != nil || !active || c.Provider != "slack" || c.TenantID != c.RoleIngress.ExternalScope || c.AppID == "" || c.BotToken == "" || c.SigningSecret == "" || c.Actions != nil || c.HandleInbound == nil || c.BotReplies == nil {
		return nil, imgateway.ErrInvalid
	}
	return &Adapter{cfg: c, now: time.Now, client: safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true)}, nil
}

func (a *Adapter) gate() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.ready && !a.closed }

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
	defer func() { a.mu.Lock(); a.closed, a.ready = true, false; a.mu.Unlock() }()
	if err := a.verifyIdentity(run); err != nil {
		return err
	}
	a.mu.Lock()
	if a.closed || run.Err() != nil {
		a.mu.Unlock()
		return imgateway.ErrForbidden
	}
	a.ready = true
	a.mu.Unlock()
	if a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	<-run.Done()
	return nil
}

func (a *Adapter) Stop(context.Context) error {
	a.mu.Lock()
	a.closed, a.ready = true, false
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// api 不回显供应商 body/error，不跟随重定向，不重试可能已产生副作用的请求。
func (a *Adapter) api(ctx context.Context, method, path string, body []byte, out any) error {
	r, err := http.NewRequestWithContext(ctx, method, "https://slack.com/api/"+path, bytes.NewReader(body))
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
	if auth.Enterprise || auth.Team != a.cfg.TenantID || auth.User != a.cfg.RoleIngress.ExternalBotID || auth.Bot == "" {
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
	return nil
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
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"files"`
		Edited json.RawMessage `json:"edited"`
	} `json:"event"`
}

func (a *Adapter) validSignature(r *http.Request, body []byte) bool {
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
	var ev envelope
	if json.Unmarshal(body, &ev) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if ev.Type == "url_verification" {
		if ev.Challenge == "" || len(ev.Challenge) > 1024 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"challenge": ev.Challenge})
		return
	}
	if ev.Type != "event_callback" || ev.Team != a.cfg.TenantID || ev.App != a.cfg.AppID {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	receiver := false
	for _, auth := range ev.Authorizations {
		if auth.Bot && !auth.Enterprise && auth.Team == a.cfg.TenantID && auth.User == a.cfg.RoleIngress.ExternalBotID {
			receiver = true
		}
	}
	if !receiver {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	e := ev.Event
	// edited/deleted/bot/system events 不成为第二条人类任务；未知类别也不进入模型。
	fileShare := e.Type == "message" && e.Subtype == "file_share"
	if (e.Type != "message" && e.Type != "app_mention") || e.Subtype != "" && !fileShare || e.Bot != "" || e.App != "" || len(e.Edited) > 0 || e.User == "" || e.User == a.cfg.RoleIngress.ExternalBotID {
		w.WriteHeader(http.StatusOK)
		return
	}
	kind := imgateway.ChatTypeGroup
	if e.ChannelType == "im" {
		kind = imgateway.ChatTypeDirect
	} else if e.Type != "app_mention" && e.ChannelType != "channel" && e.ChannelType != "group" && e.ChannelType != "mpim" {
		w.WriteHeader(http.StatusOK)
		return
	}
	attachments := ev.messageAttachments()
	if fileShare && len(attachments) == 0 {
		w.WriteHeader(http.StatusOK)
		return
	}
	thread := e.Thread
	if thread == "" {
		thread = e.TS
	}
	text := e.Text
	mentions := []imgateway.Mention{}
	for rest := text; ; {
		i := strings.Index(rest, "<@")
		if i < 0 {
			break
		}
		rest = rest[i+2:]
		j := strings.IndexByte(rest, '>')
		if j < 0 {
			break
		}
		id := strings.SplitN(rest[:j], "|", 2)[0]
		if id != "" {
			mentions = append(mentions, imgateway.Mention{Key: "<@" + rest[:j] + ">", ExternalID: id, IsBot: id == a.cfg.RoleIngress.ExternalBotID})
		}
		rest = rest[j+1:]
	}
	mentioned := false
	for _, m := range mentions {
		if m.IsBot {
			mentioned = true
			text = strings.ReplaceAll(text, m.Key, "")
		}
	}
	text = strings.TrimSpace(text)
	role := a.cfg.RoleIngress
	// 供应商私有下载 URL 不进入持久化载荷；资源只能由文件 ID 定位。
	payload, _ := json.Marshal(ev)
	in := imgateway.InboundEvent{Provider: "slack", TenantID: ev.Team, ExternalChatID: e.Channel, EventID: ev.EventID, ExternalMessageID: e.TS, ExternalThreadID: thread, ReplyInThread: e.Thread != "" && e.Thread != e.TS, SenderExternalID: e.User, SenderUserID: e.User, SenderKind: imgateway.SenderKindUser, ChatType: kind, GroupCoverage: imgateway.CoverageSubscribedMessages, Text: text, RawText: e.Text, MentionedBot: mentioned, Mentions: mentions, Attachments: attachments, UnsupportedContent: len(attachments) > 0 && text == "", Payload: payload, OccurredAt: a.now(), ConnectionID: role.ConnectionID, ManagedAgentID: role.ManagedAgentID, ExternalScope: role.ExternalScope, ReceiverExternalBotID: role.ExternalBotID, BindingGeneration: role.BindingGeneration}
	if !in.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !a.gate() || a.cfg.HandleInbound(r.Context(), in) != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// messageAttachments 为共享群生成稳定的材料 ID，同时保留文件 API 所需的原始 ID。
// 同一消息重投得到相同 ID。F1 在另一个频道或消息被转发时，保持独立的来源定位。
func (ev envelope) messageAttachments() []groupcontext.Attachment {
	var attachments []groupcontext.Attachment
	seen := map[string]bool{}
	for _, file := range ev.Event.Files {
		if !validSlackID(file.ID) || !strings.HasPrefix(file.ID, "F") || len(file.Name) > 1000 || seen[file.ID] {
			continue
		}
		id := groupcontext.Digest([]byte(strings.Join([]string{"slack", ev.Team, ev.Event.Channel, ev.Event.TS, file.ID}, "\x00")))
		attachments = append(attachments, groupcontext.Attachment{ID: id, MessageID: ev.Event.TS, ResourceKey: file.ID, Name: file.Name, Kind: "file"})
		seen[file.ID] = true
	}
	return attachments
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

func (a *Adapter) SendOutbox(context.Context, imgateway.Outbox) error { return imgateway.ErrForbidden }

// SendBotReply 在网络请求前持久化 pending；超时或回执保存失败后不能安全重发。
// 相同版本及内容的成功回执可重放；较旧版本、不同路由或同版本不同内容被拒绝。
func (a *Adapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	if reply.RoleIngress() != a.cfg.RoleIngress || reply.Provider != "slack" || reply.TenantID != a.cfg.TenantID {
		return imgateway.ErrForbidden
	}
	if reply.ID == "" || reply.ChatID == "" || reply.Threaded && reply.ReplyTo == "" || reply.Setup != nil && (!reply.Setup.Valid() || reply.Interaction != nil || reply.View != nil) {
		return imgateway.ErrInvalid
	}
	text, err := renderReply(reply)
	if err != nil || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 40000 {
		return imgateway.ErrInvalid
	}
	body := imgateway.SlackTextMessage(reply.ChatID, text)
	if reply.Setup != nil {
		body["blocks"] = setupBlocks(reply)
	}
	content, _ := json.Marshal(body)
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	previous, err := validateDelivery(reply, digest)
	if err != nil {
		return err
	}
	if previous.ReplyID == reply.ID && previous.Revision == reply.Revision {
		return nil
	}
	method := "chat.postMessage"
	if previous.TS != "" {
		method = "chat.update"
		body["ts"] = previous.TS
	} else if reply.Threaded {
		body["thread_ts"] = reply.ReplyTo
	}
	checkpoint := delivery{ReplyID: reply.ID, Chat: reply.ChatID, TS: previous.TS, Revision: reply.Revision, Role: reply.RoleIngress(), ReplyTo: reply.ReplyTo, Threaded: reply.Threaded, ChatType: reply.ChatType, Digest: digest, Pending: true}
	if err := a.saveDelivery(ctx, reply, checkpoint); err != nil {
		return err
	}
	if !a.gate() {
		return imgateway.ErrIdentityUnverified
	}
	raw, _ := json.Marshal(body)
	var receipt struct {
		Channel string `json:"channel"`
		TS      string `json:"ts"`
	}
	if err := a.api(ctx, http.MethodPost, method, raw, &receipt); err != nil {
		return err
	}
	if receipt.Channel != reply.ChatID || receipt.TS == "" || previous.TS != "" && receipt.TS != previous.TS {
		return imgateway.ErrUnavailable
	}
	checkpoint.TS, checkpoint.Pending = receipt.TS, false
	reply.ExternalMessageID = receipt.TS
	return a.saveDelivery(ctx, reply, checkpoint)
}

func (a *Adapter) saveDelivery(ctx context.Context, reply imgateway.Reply, checkpoint delivery) error {
	raw, _ := json.Marshal(checkpoint)
	return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, raw)
}

func validateDelivery(reply imgateway.Reply, digest string) (delivery, error) {
	var d delivery
	if len(reply.Delivery) == 0 {
		return d, nil
	}
	if json.Unmarshal(reply.Delivery, &d) != nil || !deliveryMatchesRoute(d, reply) {
		return d, imgateway.ErrInvalid
	}
	if adoptsGroupProgress(d, reply) {
		if d.Pending {
			// 未确认的进度可能迟到。最终答复使用独立消息，不重发进度，也不让迟到的更新覆盖结果。
			return delivery{}, nil
		}
		return d, nil
	}
	if d.Pending {
		return d, imgateway.ErrUnavailable
	}
	if !validDeliveryRevision(d, reply) {
		return d, imgateway.ErrInvalid
	}
	if reply.Revision == d.Revision && (reply.ID != d.ReplyID || digest != d.Digest) {
		return d, imgateway.ErrInvalid
	}
	return d, nil
}

// 最终 outbox 和进度分别计数。只有同路由进度才参与最终版本 1 的投递判断。
func adoptsGroupProgress(d delivery, reply imgateway.Reply) bool {
	return reply.ChatType == imgateway.ChatTypeGroup && !reply.Streaming && reply.Revision == 1 &&
		strings.HasPrefix(reply.ID, "groupchat:") && strings.HasPrefix(reply.ProgressReplyID, "group-progress:") &&
		d.ReplyID == reply.ProgressReplyID && (d.TS != "" || d.Pending)
}

func validDeliveryRevision(d delivery, reply imgateway.Reply) bool {
	return d.TS != "" && reply.Revision >= d.Revision && (d.ReplyID == reply.ID || sameSharedTopic(d.ReplyID, reply.ID))
}

func deliveryMatchesRoute(d delivery, reply imgateway.Reply) bool {
	return d.ReplyID != "" && d.Digest != "" && d.Chat == reply.ChatID && d.Role == reply.RoleIngress() && d.ReplyTo == reply.ReplyTo && d.Threaded == reply.Threaded && d.ChatType == reply.ChatType
}

// 共享 outbox 每次修订有独立 seq；前一检查点由共享服务按 messageId 查询。
// 不允许跨群/话题复用检查点；修改仍必须携带递增 revision 和已知供应商 ts。
func sameSharedTopic(previous, next string) bool {
	a, b := strings.Split(previous, ":"), strings.Split(next, ":")
	if len(a) != 4 || len(b) != 4 || a[0] != "groupchat" || b[0] != a[0] || a[1] == "" || a[2] == "" || a[1] != b[1] || a[2] != b[2] {
		return false
	}
	first, e1 := strconv.ParseInt(a[3], 10, 64)
	second, e2 := strconv.ParseInt(b[3], 10, 64)
	return e1 == nil && e2 == nil && first > 0 && second > first
}
