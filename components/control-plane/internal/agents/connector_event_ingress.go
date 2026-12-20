package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	connevent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/event"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const (
	// ConnectorEventIngressPathPrefix 是 provider 原生 Webhook 入口在公共 mux 上的前缀：
	// POST /hooks/connectors/<connectorId>。
	ConnectorEventIngressPathPrefix = "/hooks/connectors/"
	// ConnectorEventSourcePrefix 是 Connector 事件来源的前缀。部署配置的静态来源不能使用它。
	ConnectorEventSourcePrefix = "connector:"
	// maxConnectorEventIngressBody 是入站原始 body 的上限。GitHub push 等 payload 常超过
	// 事件队列的 256KiB，所以入口放宽到 5MiB；归一化后的事件仍受 Accept 的 256KiB 校验。
	maxConnectorEventIngressBody = 5 << 20
)

// connectorEventSegmentPattern 约束入口路径中的 connector id，避免任意字符
// 进入派生密钥消息或来源字符串。connector 的真实 ID 形状由 Connector 目录解析兜底。
var connectorEventSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// ConnectorEventLookup 按 connector id 解析部署级 Connector 的 provider 与启用状态。
//
// 原因：agents 包不能直接依赖 connector/git，bootstrap 用 gitconnector.Registry 的
// 只读方法实现这个端口，解析不写状态。未知 Connector 返回 ("", false, nil)；
// 入口把未知、禁用与解析失败统一按 401 处理，不向投递方暴露存在性。
type ConnectorEventLookup interface {
	ResolveEventConnector(ctx context.Context, connectorID string) (provider string, enabled bool, err error)
}

// EventAcceptor 是 Connector 事件入口入队所需的最小端口。*EventQueue 满足它；
// 单测注入假实现即可覆盖 202/409/400 映射，不依赖 Postgres。
type EventAcceptor interface {
	Accept(context.Context, automation.Event) (automation.EventReceipt, error)
}

// ConnectorEventEvidence 记录一次已验签且 payload 有效的配置投递。*EventQueue 满足它；
// 缺少此端口时不能确认验证 ping，普通业务事件仍可按原队列处理。
type ConnectorEventEvidence interface {
	RecordConnectorEventVerification(ctx context.Context, workspaceID, connectorID, provider, secretFingerprint string) error
}

// ConnectorEventIngress 是 provider 原生 Webhook 的公共入口：
// POST /hooks/connectors/<connectorId>。
//
// 它不参与 EventIngress 的静态来源与派生来源解析，而是按路径解析部署级 Connector，
// 用部署根密钥派生的密钥做 provider 验签，再把归一化事件写入同一事件队列。这样
// provider 自己的签名方案（GitHub X-Hub-Signature-256）与现有的 Cowork 信封互不影响，
// 事件落库后与其它来源共享订阅、准入和路由。
//
// 处理顺序：方法/路径 → 解析 Connector → 派生 secret → 验签 → 归一化 → 记录配置验证
// →（ping 只回复已验证）→ Accept → 202。
// 错误映射：非 POST 405；路径非法/未知/禁用/根密钥缺失/验签失败 401；body 超限 413；
// payload 非法、为空或归一化失败 400；同 ID 不同内容 409。
type ConnectorEventIngress struct {
	Queue      EventAcceptor
	Connectors ConnectorEventLookup
	Evidence   ConnectorEventEvidence
	RootSecret string
	Settings   ConnectorWebhookSettingsLookup
}

// GlobalConnectorEventScope 只用于持久化平台入站事件和验证证据，不是工作区。
const GlobalConnectorEventScope = "__connector_global__"

func GlobalConnectorEventIngressPath(connectorID string) string {
	return ConnectorEventIngressPathPrefix + connectorID
}

// 全局密钥使用独立派生域，旧工作区密钥不能投递到平台入口。
func GlobalConnectorEventSecret(rootSecret, connectorID, provider string) (string, error) {
	if len(rootSecret) < minFlowWebhookRootBytes || connectorID == "" || provider == "" {
		return "", ErrUnavailable
	}
	mac := hmac.New(sha256.New, []byte(rootSecret))
	mac.Write([]byte("connector-global/" + connectorID + ":" + provider))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// GlobalConnectorEventIngressTarget 校验平台入口的 Connector 路径段。
func GlobalConnectorEventIngressTarget(connectorID string) (string, bool) {
	if !connectorEventSegmentPattern.MatchString(connectorID) {
		return "", false
	}
	return GlobalConnectorEventIngressPath(connectorID), true
}

// ConnectorEventSource 返回 Connector 事件的来源：connector:<provider>:<connectorID>。
// 来源绑定 Connector 而不是某个 Automation，所以同一 Connector 的多个订阅共用一条入口。
func ConnectorEventSource(provider, connectorID string) string {
	return ConnectorEventSourcePrefix + provider + ":" + connectorID
}

func supportedEventSource(source string) bool {
	if !strings.HasPrefix(source, ConnectorEventSourcePrefix) {
		return true
	}
	provider, _, found := strings.Cut(strings.TrimPrefix(source, ConnectorEventSourcePrefix), ":")
	if !found {
		return false
	}
	_, supported := connevent.Lookup(provider)
	return supported
}

// ConnectorEventSecretFingerprint 返回派生入口密钥的 SHA-256 指纹。
//
// 就绪标记只保存指纹，不保存密钥；根密钥轮换后同一 (connector, provider)
// 的派生密钥变化，旧指纹不再匹配，配置需要重新验证。
func ConnectorEventSecretFingerprint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// ServeHTTP 处理一次 provider Webhook 投递。响应 body 与现有 EventIngress 保持一致，
// 成功时返回 {"eventId":…,"status":…}，失败只返回状态码。
func (h ConnectorEventIngress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	connectorID, ok := strings.CutPrefix(r.URL.Path, ConnectorEventIngressPathPrefix)
	workspaceID := GlobalConnectorEventScope
	ok = ok && connectorEventSegmentPattern.MatchString(connectorID)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	provider, secret, ok := h.resolve(r.Context(), connectorID)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConnectorEventIngressBody))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	// 先验签再解析，解析阶段不写状态：未认证的投递不能触发 provider 解析。
	if provider.Verify(secret, r.Header, raw) != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	normalized, err := provider.Normalize(r.Header, raw)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// 验签只证明投递方持有密钥；空 body、null 或 {} 同样能通过 HMAC 校验。
	// 没有实际内容的投递不能成为“配置已验证”的证据，也不能入队。
	if !connevent.HasPayloadObject(raw) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// 记录发生在 Normalize 成功之后：签名失败或 payload 无效都不会产生验证标记。
	evidenceErr := h.recordEvidence(r.Context(), workspaceID, connectorID, provider.Name(), secret)
	// GitHub ping 只有证据持久化成功才能确认验证；失败返回 503，供 provider 重试。
	if connevent.IsVerificationEvent(normalized.Type) {
		if evidenceErr != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "verified"})
		return
	}
	if h.Queue == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	receipt, err := h.Queue.Accept(r.Context(), automation.Event{
		DeliveryDigest: ConnectorEventSecretFingerprint(string(raw)),
		ID:             normalized.ID, WorkspaceID: workspaceID, Source: ConnectorEventSource(provider.Name(), connectorID),
		Type: normalized.Type, Subject: normalized.Subject, OccurredAt: normalized.OccurredAt, Data: normalized.Data,
	})
	if err != nil {
		w.WriteHeader(connectorEventIngressStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"eventId": receipt.Event.ID, "status": receipt.Status})
}

// recordEvidence 保存当前密钥的验证证据。普通事件在记录失败时仍入队，验证 ping
// 则必须将失败返回给 provider，以免未持久化就报告验证成功。
func (h ConnectorEventIngress) recordEvidence(ctx context.Context, workspaceID, connectorID, provider, secret string) error {
	if h.Evidence == nil {
		return ErrUnavailable
	}
	err := h.Evidence.RecordConnectorEventVerification(ctx, workspaceID, connectorID, provider, ConnectorEventSecretFingerprint(secret))
	if err != nil {
		slog.Error("Fusion Agents connector event verification record failed", "connectorId", connectorID)
	}
	return err
}

// resolve 选择 provider 适配器并派生入口密钥。任何一步失败都按不可用处理：
// 调用方统一回答 401，不区分“Connector 不存在”“已禁用”“没有事件 provider”。
func (h ConnectorEventIngress) resolve(ctx context.Context, connectorID string) (connevent.Provider, string, bool) {
	if h.Connectors == nil || h.Settings == nil {
		return nil, "", false
	}
	providerName, enabled, err := h.Connectors.ResolveEventConnector(ctx, connectorID)
	if err != nil {
		slog.Error("Fusion Agents connector event ingress lookup failed", "connectorId", connectorID)
		return nil, "", false
	}
	if !enabled {
		return nil, "", false
	}
	provider, known := connevent.Lookup(providerName)
	if !known {
		return nil, "", false
	}
	settings, err := h.Settings.WebhookSettings(ctx, connectorID)
	if err != nil || !settings.Enabled {
		return nil, "", false
	}
	secret, err := GlobalConnectorEventSecret(h.RootSecret, connectorID, providerName)
	if err != nil {
		return nil, "", false
	}
	return provider, secret, true
}

// connectorEventIngressStatus 映射事件队列的稳定错误：同 ID 不同内容 409、
// 字段或大小不合法 400，其余按服务器内部错误处理。
func connectorEventIngressStatus(err error) int {
	switch {
	case errors.Is(err, ErrConflict):
		return http.StatusConflict
	case errors.Is(err, ErrInvalid):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
