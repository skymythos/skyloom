package agentsservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/jackc/pgx/v5"
)

const maxEventDepth = 8

type EventQueue struct {
	Connections    *notificationconnection.Service
	DeliveryClient *http.Client
	Store          PostgresStore
	Service        *Service
	Principal      func(context.Context, string) (iam.Principal, error)
	wake           atomic.Pointer[chan struct{}]
	deliveryWake   atomic.Pointer[chan struct{}]
}

func ensureWakeChannel(slot *atomic.Pointer[chan struct{}]) chan struct{} {
	if ch := slot.Load(); ch != nil {
		return *ch
	}
	created := make(chan struct{}, 1)
	if slot.CompareAndSwap(nil, &created) {
		return created
	}
	return *slot.Load()
}

func hashValue(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (s PostgresStore) migrateEvents(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS cowork_events (
 workspace_id text NOT NULL,id text NOT NULL,source text NOT NULL,digest text NOT NULL,body jsonb NOT NULL,
 status text NOT NULL DEFAULT 'accepted',received_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,source,id));
 CREATE TABLE IF NOT EXISTS cowork_event_subscriptions(workspace_id text NOT NULL,id text NOT NULL,generation bigint NOT NULL,body jsonb NOT NULL,PRIMARY KEY(workspace_id,id));
 CREATE TABLE IF NOT EXISTS cowork_event_routes(workspace_id text NOT NULL,id text NOT NULL,event_source text NOT NULL,event_id text NOT NULL,subscription_id text NOT NULL,
 target jsonb NOT NULL,status text NOT NULL DEFAULT 'pending',run_id text NOT NULL DEFAULT '',failure text NOT NULL DEFAULT '',attempts int NOT NULL DEFAULT 0,next_at timestamptz NOT NULL DEFAULT now(),created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,id));
 CREATE INDEX IF NOT EXISTS cowork_event_routes_pending ON cowork_event_routes(next_at) WHERE status='pending';
 CREATE TABLE IF NOT EXISTS cowork_event_deliveries(workspace_id text NOT NULL,id text NOT NULL,sink_id text NOT NULL,target_url text NOT NULL,body jsonb NOT NULL,status text NOT NULL DEFAULT 'pending',attempts int NOT NULL DEFAULT 0,last_status int NOT NULL DEFAULT 0,next_at timestamptz NOT NULL DEFAULT now(),created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,id));
 CREATE TABLE IF NOT EXISTS cowork_event_delivery_attempts(workspace_id text NOT NULL,delivery_id text NOT NULL,attempt int NOT NULL,http_status int NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,delivery_id,attempt));
 ALTER TABLE cowork_event_deliveries ADD COLUMN IF NOT EXISTS binding jsonb NOT NULL DEFAULT '{}'::jsonb, ADD COLUMN IF NOT EXISTS created_by text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS run_id text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS last_error text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS max_attempts int NOT NULL DEFAULT 9;
 -- 去向由 binding 指定的不可变连接版本解析，队列不再保存可能含 token 的地址。
 ALTER TABLE cowork_event_deliveries ALTER COLUMN target_url SET DEFAULT '';
 UPDATE cowork_event_deliveries SET target_url='' WHERE target_url<>'';
 CREATE INDEX IF NOT EXISTS cowork_event_deliveries_pending ON cowork_event_deliveries(next_at) WHERE status='pending';
 CREATE INDEX IF NOT EXISTS cowork_events_pending ON cowork_events(received_at) WHERE status='accepted';
 CREATE TABLE IF NOT EXISTS cowork_connector_event_verifications(workspace_id text NOT NULL,connector_id text NOT NULL,provider text NOT NULL,secret_fingerprint text NOT NULL,verified_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,connector_id));
 -- 删除已退役的助手例行任务派生的触发器。只有例行任务入口产生 routine: 来源的事件，所以监听这个来源的触发器不会再运行。
 DELETE FROM cowork_event_subscriptions WHERE body->>'source' LIKE 'routine:%';
 -- 删除以已退役助手的服务用户创建的触发器：这些身份已停用，触发器不能再准入 Run。
 DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass('users') AND attname='kind' AND NOT attisdropped) THEN
   DELETE FROM cowork_event_subscriptions s USING users u WHERE u.kind='service' AND u.id::text=s.body->>'createdBy';
  END IF;
 END $$;`)
	if err != nil {
		return err
	}
	return s.migrateConnectorWebhookSettings(ctx)
}

// Accept acknowledges only after durable normalized ingress; no Runner is called.
func (q *EventQueue) Accept(ctx context.Context, e automation.Event) (automation.EventReceipt, error) {
	if !supportedEventSource(e.Source) {
		return automation.EventReceipt{}, ErrInvalid
	}
	if e.ID == "" || len(e.ID) > 200 || e.WorkspaceID == "" || e.Source == "" || len(e.Source) > 200 || e.Type == "" || len(e.Type) > 100 || e.Depth < 0 || e.Depth > maxEventDepth || len(e.Subject) > 200 {
		return automation.EventReceipt{}, ErrInvalid
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	e.ReceivedAt = time.Time{}
	if e.CorrelationID == "" {
		e.CorrelationID = hashValue([]string{e.WorkspaceID, e.Source, e.ID})
	}
	if len(e.CorrelationID) > 200 || len(e.CausationID) > 200 {
		return automation.EventReceipt{}, ErrInvalid
	}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) > 256<<10 {
		return automation.EventReceipt{}, ErrInvalid
	}
	digestEvent := e
	if e.WorkspaceID == GlobalConnectorEventScope {
		if !strings.HasPrefix(e.Source, ConnectorEventSourcePrefix) || e.DeliveryDigest == "" {
			return automation.EventReceipt{}, ErrInvalid
		}
		digestEvent.OccurredAt = time.Time{}
	}
	digest := hashValue(digestEvent)
	e.ReceivedAt = time.Now().UTC()
	raw, _ = json.Marshal(e)
	_, err = q.Store.Pool.Exec(ctx, `INSERT INTO cowork_events(workspace_id,source,id,digest,body) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, e.WorkspaceID, e.Source, e.ID, digest, raw)
	if err != nil {
		return automation.EventReceipt{}, err
	}
	var existing string
	if err = q.Store.Pool.QueryRow(ctx, `SELECT digest FROM cowork_events WHERE workspace_id=$1 AND source=$2 AND id=$3`, e.WorkspaceID, e.Source, e.ID).Scan(&existing); err != nil {
		return automation.EventReceipt{}, err
	}
	if existing != digest {
		return automation.EventReceipt{}, ErrConflict
	}
	pollbackoff.Notify(ensureWakeChannel(&q.wake))
	return q.Receipt(ctx, e.WorkspaceID, e.Source, e.ID)
}

// ConnectorEventVerificationLookup 读取某个 (workspace, connector) 的配置验证标记。
// *EventQueue 满足它；测试可注入假实现来覆盖发布/恢复校验，而不依赖 Postgres。
type ConnectorEventVerificationLookup interface {
	ConnectorEventVerification(ctx context.Context, workspaceID, connectorID string) (ConnectorEventVerification, bool, error)
}

// ConnectorEventVerification 是某个 (workspace, connector) 最近一次通过入口验签的
// 配置证据。它只保存派生密钥指纹和 provider，不保存密钥或事件内容。
type ConnectorEventVerification struct {
	Provider          string
	SecretFingerprint string
	VerifiedAt        time.Time
}

// RecordConnectorEventVerification 记录一次已验签且 payload 有效的 Connector 投递。
// 同一 (workspace, connector) 只保留最新一次，根密钥轮换后的下一次成功投递会覆盖旧指纹。
func (q *EventQueue) RecordConnectorEventVerification(ctx context.Context, workspaceID, connectorID, provider, secretFingerprint string) error {
	if q == nil || q.Store.Pool == nil {
		return ErrUnavailable
	}
	if workspaceID == "" || connectorID == "" || provider == "" || secretFingerprint == "" {
		return ErrInvalid
	}
	_, err := q.Store.Pool.Exec(ctx, `INSERT INTO cowork_connector_event_verifications(workspace_id,connector_id,provider,secret_fingerprint,verified_at)
VALUES($1,$2,$3,$4,now())
ON CONFLICT(workspace_id,connector_id) DO UPDATE SET provider=EXCLUDED.provider,secret_fingerprint=EXCLUDED.secret_fingerprint,verified_at=EXCLUDED.verified_at`,
		workspaceID, connectorID, provider, secretFingerprint)
	return err
}

// ConnectorEventVerification 读取某个 (workspace, connector) 最近的配置验证标记。
// 没有标记时 found=false；仓储错误原样返回，由调用方按依赖故障处理。
func (q *EventQueue) ConnectorEventVerification(ctx context.Context, workspaceID, connectorID string) (ConnectorEventVerification, bool, error) {
	if q == nil || q.Store.Pool == nil {
		return ConnectorEventVerification{}, false, ErrUnavailable
	}
	var verification ConnectorEventVerification
	err := q.Store.Pool.QueryRow(ctx, `SELECT provider,secret_fingerprint,verified_at FROM cowork_connector_event_verifications WHERE workspace_id=$1 AND connector_id=$2`,
		workspaceID, connectorID).Scan(&verification.Provider, &verification.SecretFingerprint, &verification.VerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ConnectorEventVerification{}, false, nil
	}
	if err != nil {
		return ConnectorEventVerification{}, false, err
	}
	return verification, true, nil
}

func (q *EventQueue) Receipt(ctx context.Context, workspace, source, id string) (automation.EventReceipt, error) {
	var r automation.EventReceipt
	r.Routes = []automation.EventRoute{}
	var raw []byte
	err := q.Store.Pool.QueryRow(ctx, `SELECT body,status FROM cowork_events WHERE workspace_id=$1 AND source=$2 AND id=$3`, workspace, source, id).Scan(&raw, &r.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(raw, &r.Event); err != nil {
		return r, err
	}
	rows, err := q.Store.Pool.Query(ctx, `SELECT id,subscription_id,status,run_id,failure,attempts FROM cowork_event_routes WHERE workspace_id=$1 AND event_source=$2 AND event_id=$3 ORDER BY id`, workspace, source, id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var route automation.EventRoute
		if err = rows.Scan(&route.ID, &route.SubscriptionID, &route.Status, &route.RunID, &route.Failure, &route.Attempts); err != nil {
			return r, err
		}
		r.Routes = append(r.Routes, route)
	}
	return r, rows.Err()
}
func (q *EventQueue) List(ctx context.Context, workspace string) ([]automation.Event, error) {
	rows, err := q.Store.Pool.Query(ctx, `SELECT (body-'data') || '{"data":{}}'::jsonb FROM cowork_events WHERE workspace_id=$1 ORDER BY received_at DESC,id LIMIT 200`, workspace)
	if err != nil {
		return nil, err
	}
	return listJSON[automation.Event](rows)
}
func (q *EventQueue) Subscriptions(ctx context.Context, workspace string) ([]automation.Subscription, error) {
	rows, err := q.Store.Pool.Query(ctx, `SELECT body FROM cowork_event_subscriptions WHERE workspace_id=$1 ORDER BY id`, workspace)
	if err != nil {
		return nil, err
	}
	return listJSON[automation.Subscription](rows)
}
func (q *EventQueue) SaveSubscription(ctx context.Context, p iam.Principal, s automation.Subscription, expected uint64) (automation.Subscription, error) {
	if !allowed(p, s.WorkspaceID, true) {
		return s, ErrForbidden
	}
	if s.ID == "" || len(s.ID) > 100 || s.Source == "" || len(s.Source) > 200 || !supportedEventSource(s.Source) || s.Type == "" || len(s.Type) > 100 || reservedRequestSource(s.Source) || len(s.Mapping) > 64 {
		return s, ErrInvalid
	}
	if err := automation.ValidateEventFilters(s.Filters); err != nil {
		return s, ErrInvalid
	}
	// Only the caller can grant their execution identity. Editing cannot silently retain another actor.
	if s.Inputs == nil {
		s.Inputs = map[string]any{}
	}
	if s.Mapping == nil {
		s.Mapping = map[string]string{}
	}
	s.CreatedBy = p.SubjectID
	s.Generation = expected + 1
	rev, err := q.Store.GetRevision(ctx, s.WorkspaceID, s.DefinitionID, s.Revision)
	if err != nil {
		return s, err
	}
	if s.Enabled {
		if err := validateConnectorSubscriptionRepository(rev.Definition, s); err != nil {
			return s, err
		}
	}
	if s.Enabled {
		if rev.Schema == automation.ManagedAgentVersion {
			_, err = q.Service.verifiedRevision(ctx, p, s.WorkspaceID, s.DefinitionID, s.Revision, nil)
		} else {
			_, err = q.Service.compileDefinition(ctx, p, rev.Definition)
		}
		if err != nil {
			return s, err
		}
	}
	fields := map[string]bool{}
	for _, f := range automation.ParameterFields(rev.Definition.Graph) {
		fields[f.Name] = true
	}
	for name, path := range s.Mapping {
		if !fields[name] || reservedStateInput(rev.Definition, name) || path == "" || len(path) > 200 {
			return s, ErrInvalid
		}
		if _, ok := s.Inputs[name]; ok {
			return s, ErrInvalid
		}
	}
	for name := range s.Inputs {
		if !fields[name] || reservedStateInput(rev.Definition, name) {
			return s, ErrInvalid
		}
	}
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > 128<<10 {
		return s, ErrInvalid
	}
	tag, err := q.Store.Pool.Exec(ctx, `INSERT INTO cowork_event_subscriptions(workspace_id,id,generation,body) SELECT $1,$2,$3,$4 WHERE $5=0 ON CONFLICT(workspace_id,id) DO NOTHING`, s.WorkspaceID, s.ID, s.Generation, raw, expected)
	if expected > 0 {
		tag, err = q.Store.Pool.Exec(ctx, `UPDATE cowork_event_subscriptions SET generation=$3,body=$4 WHERE workspace_id=$1 AND id=$2 AND generation=$5`, s.WorkspaceID, s.ID, s.Generation, raw, expected)
	}
	if err != nil {
		return s, err
	}
	if tag.RowsAffected() != 1 {
		return s, ErrConflict
	}
	return s, nil
}

// RouteOne snapshots subscriptions when the event is consumed. Retries never re-route it.
func (q *EventQueue) RouteOne(ctx context.Context) (bool, error) {
	tx, err := q.Store.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT body FROM cowork_events WHERE status='accepted' ORDER BY received_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var e automation.Event
	if err = json.Unmarshal(raw, &e); err != nil {
		return false, err
	}
	if e.WorkspaceID == GlobalConnectorEventScope {
		return q.routeGlobalConnectorWithSavepoint(ctx, tx, e)
	}
	if err = q.enqueueDeliveries(ctx, tx, e); err != nil {
		return false, err
	}
	targets := []automation.Subscription{}
	if directRequest(e.Source, e.Type) {
		b, _ := json.Marshal(e.Data["target"])
		var s automation.Subscription
		if err = json.Unmarshal(b, &s); err != nil {
			return false, err
		}
		targets = append(targets, s)
	} else if routable(e) {
		rows, err := tx.Query(ctx, `SELECT s.body FROM cowork_event_subscriptions s WHERE s.workspace_id=$1 AND s.body->>'enabled'='true' AND s.body->>'source'=$2 AND s.body->>'type'=$3 AND (COALESCE(s.body->>'subject','')='' OR s.body->>'subject'=$4) AND NOT EXISTS(SELECT 1 FROM cowork_dag_definitions d WHERE d.workspace_id=s.workspace_id AND d.id=s.body->>'definitionId' AND (d.paused OR d.deleted_at IS NOT NULL))`, e.WorkspaceID, e.Source, e.Type, e.Subject)
		if err != nil {
			return false, err
		}
		targets, err = listJSON[automation.Subscription](rows)
		if err != nil {
			return false, err
		}
	}
	matched := 0
	for _, s := range targets {
		if !matchesEventFilters(e, s.Filters) {
			continue
		}
		matched++
		if err = insertEventRoute(ctx, tx, e.WorkspaceID, e, s); err != nil {
			return false, err
		}
	}
	status := "routed"
	if matched == 0 {
		status = "unmatched"
	}
	if e.Depth >= maxEventDepth {
		status = "depth_limited"
	}
	if _, err = tx.Exec(ctx, `UPDATE cowork_events SET status=$4 WHERE workspace_id=$1 AND source=$2 AND id=$3`, e.WorkspaceID, e.Source, e.ID, status); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func eventInputs(e automation.Event, s automation.Subscription) (map[string]any, error) {
	inputs := map[string]any{}
	maps.Copy(inputs, s.Inputs)
	for name, path := range s.Mapping {
		var value any = e.Data
		for part := range strings.SplitSeq(path, ".") {
			m, ok := value.(map[string]any)
			if !ok {
				return nil, ErrInvalid
			}
			value, ok = m[part]
			if !ok {
				return nil, ErrInvalid
			}
		}
		inputs[name] = value
	}
	return inputs, nil
}

// ConsumeOne holds a row lock and a definition admission lock through Run insertion.
// Runner execution happens later, outside this transaction, in the existing Worker.
func (q *EventQueue) ConsumeOne(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, err := q.Store.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	return q.consume(ctx, tx)
}

// runTrigger 在准入时冻结源事件。
func runTrigger(event automation.Event) *automation.RunTrigger {
	kind := "event"
	if strings.HasPrefix(event.Source, FlowAPISourcePrefix) && event.Type == "cowork.run.requested" {
		kind = "api"
	} else if strings.HasPrefix(event.Source, "manual:") && event.Type == "cowork.run.requested" {
		kind = "manual"
	}
	return &automation.RunTrigger{Kind: kind, EventID: event.ID, Source: event.Source, Type: event.Type}
}

func directRequest(source, eventType string) bool {
	return eventType == "cowork.run.requested" && reservedRequestSource(source)
}

func reservedRequestSource(source string) bool {
	return strings.HasPrefix(source, "manual:") || strings.HasPrefix(source, FlowAPISourcePrefix)
}

// Invoke keeps the legacy Run response, but it durably enters the event queue first.
// Callers should prefer event-create when they need asynchronous admission receipts.
func (q *EventQueue) Invoke(ctx context.Context, p iam.Principal, workspace, id string, version uint64, inputs map[string]any, key string, origins ...*automation.MessageOrigin) (automation.Run, error) {
	receipt, err := q.RequestRun(ctx, p, workspace, id, version, inputs, key, origins...)
	if err != nil {
		return automation.Run{}, err
	}
	if err = priorAdmission(receipt); err != nil {
		return automation.Run{}, err
	}
	for range 32 {
		if _, err = q.RouteOne(ctx); err != nil {
			return automation.Run{}, err
		}
		if _, err = q.ConsumeOne(ctx); err != nil {
			return automation.Run{}, err
		}
		receipt, err = q.Receipt(ctx, workspace, receipt.Event.Source, receipt.Event.ID)
		if err != nil {
			return automation.Run{}, err
		}
		if runID, routeErr := receiptRun(receipt); routeErr != nil {
			return automation.Run{}, routeErr
		} else if runID != "" {
			return q.Store.GetRun(ctx, workspace, runID)
		}
		if pendingErr := receiptPendingUnavailable(receipt); pendingErr != nil {
			return automation.Run{}, pendingErr
		}

	}
	return automation.Run{}, fmt.Errorf("%w: event accepted; query event-get with the original idempotency key", ErrUnavailable)
}
func (q *EventQueue) RequestRun(ctx context.Context, p iam.Principal, workspace, id string, version uint64, inputs map[string]any, key string, origins ...*automation.MessageOrigin) (automation.EventReceipt, error) {
	if !allowed(p, workspace, true) {
		return automation.EventReceipt{}, ErrForbidden
	}
	if key == "" || len(key) > 200 {
		return automation.EventReceipt{}, ErrInvalid
	}
	// Identity cannot be supplied in the event payload by an external producer.
	target := automation.Subscription{ID: "manual", WorkspaceID: workspace, DefinitionID: id, Revision: version, CreatedBy: p.SubjectID, Inputs: inputs}
	if len(origins) > 0 {
		target.Origin = origins[0]
	}
	return q.Accept(ctx, automation.Event{ID: key, WorkspaceID: workspace, Source: "manual:" + p.SubjectID, Type: "cowork.run.requested", Data: map[string]any{"target": target}})
}
func (q *EventQueue) Worker(ctx context.Context) {
	backoff := pollbackoff.NewIdle(time.Second)
	wake := ensureWakeChannel(&q.wake)
	for {
		if _, stopped := backoff.Wait(ctx, wake); stopped {
			return
		}
		if q.drainEventPass(ctx) {
			backoff.Reset()
		}
	}
}

func (q *EventQueue) drainEventPass(ctx context.Context) bool {
	worked := false
	for range 32 {
		ok, err := q.RouteOne(ctx)
		if err != nil {
			slog.Error("Cowork event worker iteration failed", "step", "route", "error", err)
		}
		if err != nil || !ok {
			break
		}
		worked = true
		pollbackoff.Notify(ensureWakeChannel(&q.deliveryWake))
	}
	for range 32 {
		ok, err := q.ConsumeOne(ctx)
		if err != nil {
			slog.Error("Cowork event worker iteration failed", "step", "consume", "error", err)
		}
		if err != nil || !ok {
			break
		}
		worked = true
	}
	return worked
}

func (s eventRunStore) GetRevision(ctx context.Context, workspace, id string, version uint64) (automation.Revision, error) {
	return readJSON[automation.Revision](s.tx.QueryRow(ctx, `SELECT body FROM cowork_dag_revisions WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, workspace, id, version))
}

func (s eventRunStore) LatestSuccessfulRun(ctx context.Context, workspace, definition string) (automation.Run, error) {
	return latestSuccessfulRun(ctx, s.tx, workspace, definition)
}

func (q *EventQueue) DeliveryWorker(ctx context.Context) {
	backoff := pollbackoff.NewIdle(time.Second)
	wake := ensureWakeChannel(&q.deliveryWake)
	for {
		if _, stopped := backoff.Wait(ctx, wake); stopped {
			return
		}
		if q.drainDeliveryPass(ctx) {
			backoff.Reset()
		}
	}
}

func (q *EventQueue) drainDeliveryPass(ctx context.Context) bool {
	worked := false
	for range 8 {
		ok, err := q.DeliverOne(ctx)
		if err != nil {
			slog.Error("Cowork event worker iteration failed", "step", "deliver", "error", err)
		}
		if err != nil || !ok {
			break
		}
		worked = true
	}
	return worked
}

func receiptRun(receipt automation.EventReceipt) (string, error) {
	for _, route := range receipt.Routes {
		if route.RunID != "" {
			return route.RunID, nil
		}
		if err := routeError(route.Status, route.Failure); err != nil {
			return "", err
		}
	}
	return "", nil
}

func receiptPendingUnavailable(receipt automation.EventReceipt) error {
	for _, route := range receipt.Routes {
		if route.Status != "pending" || route.Attempts < 1 {
			continue
		}
		if err := unavailableRouteError(route.Failure); err != nil {
			return err
		}
	}
	return nil
}
