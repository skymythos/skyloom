package dingtalk

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/gorilla/websocket"
)

const (
	defaultAPIBase    = "https://api.dingtalk.com"
	defaultOAPIBase   = "https://oapi.dingtalk.com"
	callbackTopic     = "/v1.0/im/bot/messages/get"
	cardCallbackTopic = "/v1.0/card/instances/callback"
)

func (a *Adapter) apiBaseURL() string {
	if a.apiBase != "" {
		return a.apiBase
	}
	return defaultAPIBase
}

func (a *Adapter) oapiBaseURL() string {
	if a.oapiBase != "" {
		return a.oapiBase
	}
	return defaultOAPIBase
}

// post 不输出供应商响应或凭据，也不重试结果未知的外部副作用。
func (a *Adapter) post(ctx context.Context, path, token string, input, output any) error {
	return a.requestJSON(ctx, http.MethodPost, a.apiBaseURL()+path, token, input, output)
}

func (a *Adapter) requestJSON(ctx context.Context, method, endpoint, token string, input, output any) error {
	req, err := newJSONRequest(ctx, method, endpoint, token, input)
	if err != nil {
		return err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return imgateway.ErrUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	return decodeJSONResponse(resp, output)
}

func newJSONRequest(ctx context.Context, method, endpoint, token string, input any) (*http.Request, error) {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return nil, imgateway.ErrInvalid
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, imgateway.ErrInvalid
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("x-acs-dingtalk-access-token", token)
	}
	return req, nil
}

func decodeJSONResponse(resp *http.Response, output any) error {
	raw, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 || (output != nil && json.Unmarshal(raw, output) != nil) {
		return imgateway.ErrUnavailable
	}
	return nil
}

func (a *Adapter) open(ctx context.Context) (string, error) {
	subs := []map[string]string{{"type": "CALLBACK", "topic": callbackTopic}}
	if a.cfg.RoleActions != nil || a.cfg.Actions != nil {
		subs = append(subs, map[string]string{"type": "CALLBACK", "topic": cardCallbackTopic})
	}
	request := struct {
		ClientID      string              `json:"clientId"`
		ClientSecret  string              `json:"clientSecret"`
		Subscriptions []map[string]string `json:"subscriptions"`
	}{a.cfg.AppID, a.cfg.AppSecret, subs}
	var response struct {
		Endpoint string `json:"endpoint"`
		Ticket   string `json:"ticket"`
	}
	if err := a.post(ctx, "/v1.0/gateway/connections/open", "", request, &response); err != nil {
		return "", err
	}
	u, err := url.Parse(response.Endpoint)
	if err != nil || !trustedStreamEndpoint(u) || response.Ticket == "" {
		return "", imgateway.ErrUnavailable
	}
	q := u.Query()
	if q.Has("ticket") {
		return "", imgateway.ErrUnavailable
	}
	q.Set("ticket", response.Ticket)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// 连接票据只交给官方 Stream 服务，不能跟随响应中的任意 WebSocket 地址。
func trustedStreamEndpoint(u *url.URL) bool {
	return u.Scheme == "wss" && u.User == nil && u.Fragment == "" &&
		strings.HasSuffix(strings.ToLower(u.Hostname()), ".dingtalk.com") &&
		(u.Port() == "" || u.Port() == "443")
}

type streamMessage struct {
	Type    string `json:"type"`
	Headers struct {
		Topic     string `json:"topic"`
		MessageID string `json:"messageId"`
	} `json:"headers"`
	Data string `json:"data"`
}

type streamAck struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Headers map[string]string `json:"headers"`
	Data    string            `json:"data"`
}

// receive 是 WebSocket 的唯一读写者，ACK 不会并发交错。
// 钉钉机器人回调没有重投保证，受理失败不能通过 ACK 宣称已持久化。
func (a *Adapter) receive(ctx context.Context, conn *websocket.Conn) error {
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return imgateway.ErrUnavailable
		}
		var msg streamMessage
		if json.Unmarshal(raw, &msg) != nil || msg.Headers.MessageID == "" {
			return imgateway.ErrUnavailable
		}
		ack, err := a.acknowledge(ctx, msg)
		if err != nil {
			return err
		}
		if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return imgateway.ErrUnavailable
		}
		if err := conn.WriteJSON(ack); err != nil {
			return imgateway.ErrUnavailable
		}
	}
}

func (a *Adapter) acknowledge(ctx context.Context, msg streamMessage) (streamAck, error) {
	if msg.Type == "SYSTEM" && msg.Headers.Topic == "disconnect" {
		return streamAck{}, imgateway.ErrUnavailable
	}
	ack := streamAck{Code: 200, Message: "OK", Headers: map[string]string{"messageId": msg.Headers.MessageID, "contentType": "application/json"}, Data: `{"response":null}`}
	switch {
	case msg.Type == "SYSTEM" && msg.Headers.Topic == "ping":
		ack.Data = msg.Data
	case msg.Type == "CALLBACK" && msg.Headers.Topic == callbackTopic:
		if a.handleCallback(ctx, msg) != nil {
			ack.Code, ack.Message = 500, "FAIL"
		}
	case msg.Type == "CALLBACK" && msg.Headers.Topic == cardCallbackTopic:
		if data, err := a.handleCardCallback(ctx, msg); err != nil {
			ack.Code, ack.Message = 500, "FAIL"
		} else if data != "" {
			ack.Data = data
		}
	default:
		ack.Code, ack.Message = 500, "FAIL"
	}
	return ack, nil
}
