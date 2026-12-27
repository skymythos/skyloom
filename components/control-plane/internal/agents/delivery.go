package agentsservice

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/jackc/pgx/v5"
)

// EventSink 只承载投递器解析后的传输参数，不能作为业务配置输入。
type EventSink struct {
	ID           string
	WorkspaceID  string
	URL          string
	Secret       string
	AuthType     string
	HeaderName   string
	Username     string
	ResponseType string
	// AllowedIPs 仅供部署策略精确授权私网地址，不接受业务请求赋值。
	AllowedIPs []string
}

func publicAddress(ip net.IP) bool {
	address, ok := netip.AddrFromSlice(ip)
	// 通知固定使用严格公网规则，不继承 MCP 的允许内网开关。
	return ok && (mcpendpoint.Policy{}).AllowsAddress(address)
}
func sinkClient(sink EventSink) *http.Client {
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no destination")
		}
		for _, ip := range ips {
			if !sinkAddressAllowed(ip.IP, sink) {
				return nil, fmt.Errorf("destination denied")
			}
		}
		// Connect to the validated address; no second DNS lookup or ambient proxy.
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}}
	return safehttp.NewWithTransport(transport, 10*time.Second, true)
}
func (q *EventQueue) enqueueDeliveries(ctx context.Context, tx pgx.Tx, event automation.Event) error {
	if trialEvent(event) || event.Source != "cowork" {
		return nil
	}
	raw, err := json.Marshal(event.Data)
	if err != nil {
		return err
	}
	var notice notificationEvent
	if err = json.Unmarshal(raw, &notice); err != nil {
		return err
	}
	if !validNotificationEvent(event, notice) {
		return nil
	}
	for _, rule := range notice.Notifications {
		if slices.Contains(rule.Events, notice.Status) {
			if err = q.enqueueNotification(ctx, tx, event, rule, notice.CreatedBy, notice.RunID); err != nil {
				return err
			}
		}
	}
	return nil
}

type deliveryRecord struct {
	workspace, id, sinkID, owner string
	payload, binding             []byte
	attempts, maximum            int
}

// DeliverOne 仅锁定一条投递记录，十秒HTTP超时限制锁持有时间；重试不调用执行器。
func (q *EventQueue) DeliverOne(ctx context.Context) (bool, error) {
	var record deliveryRecord
	err := q.Store.Pool.QueryRow(ctx, `SELECT workspace_id,id,sink_id,body,attempts,binding,created_by,max_attempts FROM cowork_event_deliveries WHERE status='pending' AND next_at<=now() ORDER BY next_at LIMIT 1`).Scan(&record.workspace, &record.id, &record.sinkID, &record.payload, &record.attempts, &record.binding, &record.owner, &record.maximum)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// 授权解析可能读取同一数据库；必须在领取行锁前完成，不能嵌套占用连接池。
	sink, request, refusal := q.prepareDelivery(ctx, record)
	tx, err := q.Store.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	err = tx.QueryRow(ctx, `SELECT attempts,max_attempts FROM cowork_event_deliveries WHERE workspace_id=$1 AND id=$2 AND status='pending' AND next_at<=now() FOR UPDATE SKIP LOCKED`, record.workspace, record.id).Scan(&record.attempts, &record.maximum)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	result := deliveryResult{}
	if refusal != nil {
		result = *refusal
	} else {
		result = q.transmitDelivery(sink, request)
	}
	record.attempts++
	if record.attempts >= record.maximum && result.status == "pending" {
		result.status = "dead"
	}
	if err = saveDeliveryAttempt(ctx, tx, record, result); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

type deliveryResult struct {
	status string
	code   int
	reason string
}

func (q *EventQueue) transmitDelivery(sink EventSink, req *http.Request) deliveryResult {
	client := q.DeliveryClient
	if client == nil {
		client = sinkClient(sink)
	}
	res, err := client.Do(req)
	if err != nil {
		return deliveryResult{status: "pending", reason: "request_failed"}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return responseResult(sink.ResponseType, res)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	status := "pending"
	if res.StatusCode != 429 && res.StatusCode < 500 {
		status = "dead"
	}
	reason := "destination_rejected"
	switch res.StatusCode {
	case http.StatusUnauthorized:
		reason = "authentication_failed"
	case http.StatusForbidden:
		reason = "permission_denied"
	case http.StatusTooManyRequests:
		reason = "rate_limited"
	}
	return deliveryResult{status: status, code: res.StatusCode, reason: reason}
}

func saveDeliveryAttempt(ctx context.Context, tx pgx.Tx, record deliveryRecord, result deliveryResult) error {
	delays := []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour}
	_, err := tx.Exec(ctx, `UPDATE cowork_event_deliveries SET status=$3,attempts=$4,last_status=$5,next_at=$6,last_error=$7 WHERE workspace_id=$1 AND id=$2`, record.workspace, record.id, result.status, record.attempts, result.code, time.Now().Add(delays[min(record.attempts-1, len(delays)-1)]), result.reason)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cowork_event_delivery_attempts(workspace_id,delivery_id,attempt,http_status) VALUES($1,$2,$3,$4)`, record.workspace, record.id, record.attempts, result.code)
	return err
}

func (q *EventQueue) Deliveries(ctx context.Context, workspace string) ([]map[string]any, error) {
	rows, err := q.Store.Pool.Query(ctx, `SELECT jsonb_build_object('id',id,'connectionId',sink_id,'runId',run_id,'lastError',last_error,'status',status,'attempts',attempts,'lastStatus',last_status,'nextAt',next_at) FROM cowork_event_deliveries WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 200`, workspace)
	if err != nil {
		return nil, err
	}
	return listJSON[map[string]any](rows)
}
func (q *EventQueue) RetryDelivery(ctx context.Context, pWorkspace, id string) error {
	tag, err := q.Store.Pool.Exec(ctx, `UPDATE cowork_event_deliveries SET status='pending',next_at=now(),max_attempts=attempts+9 WHERE workspace_id=$1 AND id=$2 AND status='dead' AND last_error NOT IN ('message_template_invalid','export_field_unavailable','payload_too_large')`, pWorkspace, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (q *EventQueue) RetryDeliveryAuthorized(ctx context.Context, p iam.Principal, workspace, id string) error {
	if !allowed(p, workspace, true) {
		return ErrForbidden
	}
	return q.RetryDelivery(ctx, workspace, id)
}

func sinkAddressAllowed(ip net.IP, sink EventSink) bool {
	if publicAddress(ip) {
		return true
	}
	if ip == nil || !ip.IsPrivate() {
		return false
	}
	for _, value := range sink.AllowedIPs {
		if ip.Equal(net.ParseIP(value)) {
			return true
		}
	}
	return false
}

func validNotificationEvent(event automation.Event, notice notificationEvent) bool {
	return notice.CreatedBy != "" && notice.RunID != "" && terminalRunStatus(notice.Status) && event.Type == "cowork.run."+notice.Status
}

func (q *EventQueue) prepareDelivery(ctx context.Context, record deliveryRecord) (EventSink, *http.Request, *deliveryResult) {
	var binding automation.NotificationSnapshot
	if json.Unmarshal(record.binding, &binding) != nil || binding.ConnectionID != record.sinkID || binding.ConnectionRevision == 0 {
		return EventSink{}, nil, &deliveryResult{status: "dead", reason: "invalid_connection_snapshot"}
	}
	sink, err := q.deliverySink(ctx, record.workspace, record.owner, binding)
	if err != nil {
		return EventSink{}, nil, connectionFailure(err)
	}
	payload := record.payload
	targetURL := sink.URL
	if sink.AuthType == "lark_signature" {
		payload, err = signedLarkMessage(payload, sink.Secret)
		if err != nil {
			return EventSink{}, nil, &deliveryResult{status: "dead", reason: "message_template_invalid"}
		}
	}
	if sink.AuthType == "dingtalk_signature" {
		targetURL, err = signedDingTalkWebhookURL(sink.URL, sink.Secret, time.Now())
		if err != nil {
			return EventSink{}, nil, &deliveryResult{status: "dead", reason: "invalid_destination"}
		}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", targetURL, bytes.NewReader(payload))
	if err != nil {
		return EventSink{}, nil, &deliveryResult{status: "dead", reason: "invalid_destination"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cowork-Event-ID", record.id)
	switch sink.AuthType {
	case "hmac":
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(sink.Secret))
		mac.Write([]byte(timestamp + "."))
		mac.Write(record.payload)
		req.Header.Set("X-Cowork-Timestamp", timestamp)
		req.Header.Set("X-Cowork-Signature", hex.EncodeToString(mac.Sum(nil)))
	case "bearer", "oauth2":
		req.Header.Set("Authorization", "Bearer "+sink.Secret)
	case "header":
		req.Header.Set(sink.HeaderName, sink.Secret)
	case "basic":
		req.SetBasicAuth(sink.Username, sink.Secret)
	case "none", "lark_signature", "dingtalk_signature":
	default:
		return EventSink{}, nil, &deliveryResult{status: "dead", reason: "invalid_authentication"}
	}

	return sink, req, nil
}

func connectionFailure(err error) *deliveryResult {
	if errors.Is(err, notificationconnection.ErrAuthorization) {
		return &deliveryResult{status: "dead", reason: "authentication_failed"}
	}
	status := "pending"
	if errors.Is(err, notificationconnection.ErrForbidden) || errors.Is(err, notificationconnection.ErrNotFound) || errors.Is(err, notificationconnection.ErrConflict) || errors.Is(err, ErrConflict) || errors.Is(err, iam.ErrAuthenticationFailed) {
		status = "dead"
	}
	return &deliveryResult{status: status, reason: "connection_unavailable"}
}
