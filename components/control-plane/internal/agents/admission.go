package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

// admissionDeadline 是路由从接受到准入的最长等待时间。
const admissionDeadline = 24 * time.Hour

// rowQuerier 是准入复核需要的最小事务接口。测试用假实现替代 Postgres。
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// eventRoute 是 ConsumeOne 锁定的一条待准入路由。target 是路由时冻结的订阅。
type eventRoute struct {
	workspace, id, source, eventID string
	target                         []byte
	created                        time.Time
}

// routeOutcome 是路由的结束状态和原因。原因是稳定的机器码，不是文字说明：
// 它被写进路由行，Console 按代码显示原因。
type routeOutcome struct{ status, reason string }

// done 为 true 时，路由以这个结果结束，不创建 Run。
func (o routeOutcome) done() bool { return o.status != "" }

// admission 是通过复核的路由：冻结的订阅和当前执行身份。
type admission struct {
	target    automation.Subscription
	principal iam.Principal
}

// consume 在调用方的事务中认领一条路由，复核准入并创建 Run。
// 没有待准入的路由时返回 false。
func (q *EventQueue) consume(ctx context.Context, tx pgx.Tx) (bool, error) {
	route, err := claimRoute(ctx, tx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a, out, err := q.admit(ctx, tx, route)
	if err != nil {
		return false, err
	}
	if out.done() {
		return finishRoute(ctx, tx, route, out)
	}
	run, out, err := q.startRun(ctx, tx, route, a)
	if err != nil {
		return false, err
	}
	if out.done() {
		return finishRoute(ctx, tx, route, out)
	}
	if _, err = tx.Exec(ctx, `UPDATE cowork_event_routes SET status='admitted',run_id=$3,failure='',attempts=attempts+1 WHERE workspace_id=$1 AND id=$2`, route.workspace, route.id, run.ID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func claimRoute(ctx context.Context, tx rowQuerier) (eventRoute, error) {
	var r eventRoute
	err := tx.QueryRow(ctx, `SELECT workspace_id,id,event_source,event_id,target,created_at FROM cowork_event_routes WHERE status='pending' AND next_at<=now() ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&r.workspace, &r.id, &r.source, &r.eventID, &r.target, &r.created)
	return r, err
}

func finishRoute(ctx context.Context, tx pgx.Tx, route eventRoute, out routeOutcome) (bool, error) {
	if _, err := tx.Exec(ctx, `UPDATE cowork_event_routes SET status=$3,failure=$4,attempts=attempts+1,next_at=now()+interval '10 seconds' WHERE workspace_id=$1 AND id=$2`, route.workspace, route.id, out.status, out.reason); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// admit 在同一事务中按顺序复核路由：准入期限、定义未删除且未暂停、订阅仍启用且代次不变、
// 执行身份仍可写工作区、忙时策略。结果 done 时，路由以该结果结束。
func (q *EventQueue) admit(ctx context.Context, tx rowQuerier, route eventRoute) (admission, routeOutcome, error) {
	var a admission
	if !supportedEventSource(route.source) {
		return a, routeOutcome{"rejected", "unsupported_event_provider"}, nil
	}
	if time.Since(route.created) > admissionDeadline {
		return a, routeOutcome{"expired", "admission_deadline_exceeded"}, nil
	}
	if err := json.Unmarshal(route.target, &a.target); err != nil {
		return a, routeOutcome{}, err
	}
	out, err := definitionOutcome(ctx, tx, route, a.target.DefinitionID)
	if err != nil || out.done() {
		return a, out, err
	}
	out, err = subscriptionOutcome(ctx, tx, route, a.target)
	if err != nil || out.done() {
		return a, out, err
	}
	out, err = tokenOutcome(ctx, tx, route)
	if err != nil || out.done() {
		return a, out, err
	}
	subject := a.target.CreatedBy
	if a.principal, out = q.executionPrincipal(ctx, route.workspace, subject); out.done() {
		return a, out, nil
	}
	out, err = busyOutcome(ctx, tx, route, a.target)
	return a, out, err
}

// definitionOutcome 复核路由目标定义的生命周期。已删除的定义拒绝全部来源；
// 已暂停的定义只放行手动运行。没有定义行时按存量数据放行。
func definitionOutcome(ctx context.Context, tx rowQuerier, route eventRoute, definitionID string) (routeOutcome, error) {
	var paused, deleted bool
	err := tx.QueryRow(ctx, `SELECT paused,deleted_at IS NOT NULL FROM cowork_dag_definitions WHERE workspace_id=$1 AND id=$2`, route.workspace, definitionID).Scan(&paused, &deleted)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return routeOutcome{}, nil
	case err != nil:
		return routeOutcome{}, err
	case deleted:
		return routeOutcome{"rejected", "definition_deleted"}, nil
	case paused && !strings.HasPrefix(route.source, "manual:"):
		return routeOutcome{"canceled", "definition_paused"}, nil
	}
	return routeOutcome{}, nil
}

// subscriptionOutcome 复核外部事件的订阅。直接运行请求没有订阅，直接通过。
func subscriptionOutcome(ctx context.Context, tx rowQuerier, route eventRoute, target automation.Subscription) (routeOutcome, error) {
	if directRequest(route.source, "cowork.run.requested") {
		return routeOutcome{}, nil
	}
	sub, err := readJSON[automation.Subscription](tx.QueryRow(ctx, `SELECT body FROM cowork_event_subscriptions WHERE workspace_id=$1 AND id=$2 FOR SHARE`, route.workspace, target.ID))
	if errors.Is(err, ErrNotFound) {
		return routeOutcome{"canceled", "subscription_removed"}, nil
	}
	if err != nil {
		return routeOutcome{}, err
	}
	if !sub.Enabled || sub.Generation != target.Generation {
		return routeOutcome{"canceled", "subscription_disabled"}, nil
	}
	return routeOutcome{}, nil
}

// tokenOutcome 在准入时复核统一 OpenAPI Key，使吊销和过期立即作用于已接受的请求。
func tokenOutcome(ctx context.Context, tx rowQuerier, route eventRoute) (routeOutcome, error) {
	if !strings.HasPrefix(route.source, FlowAPISourcePrefix) {
		return routeOutcome{}, nil
	}
	var invalid bool
	err := tx.QueryRow(ctx, `SELECT revoked_at IS NOT NULL OR expires_at<=now() FROM platform_openapi_keys WHERE id=$1 FOR SHARE`,
		strings.TrimPrefix(route.source, FlowAPISourcePrefix)).Scan(&invalid)
	if errors.Is(err, pgx.ErrNoRows) || invalid {
		return routeOutcome{"canceled", "token_revoked"}, nil
	}
	return routeOutcome{}, err
}

// executionPrincipal 读取订阅创建者的当前身份。身份服务故障时路由稍后重试。
func (q *EventQueue) executionPrincipal(ctx context.Context, workspace, subject string) (iam.Principal, routeOutcome) {
	if q.Principal == nil {
		return iam.Principal{}, routeOutcome{"pending", "identity_resolver_unavailable"}
	}
	p, err := q.Principal(ctx, subject)
	if err != nil && !errors.Is(err, iam.ErrAuthenticationFailed) {
		return p, routeOutcome{"pending", "identity_service_unavailable"}
	}
	if err != nil || p.SubjectID != subject || !allowed(p, workspace, true) {
		return p, routeOutcome{"rejected", "execution_identity_unauthorized"}
	}
	return p, routeOutcome{}
}

// awaitingPreviousRun 是自动触发在定义忙时排队等待的结果。
var awaitingPreviousRun = routeOutcome{"pending", "awaiting_previous_run"}

// errFlowBusy 报告触发因定义忙而被跳过。
var errFlowBusy = fmt.Errorf("%w: flow_busy", ErrConflict)

// busyOutcome 在定义有活动 Run 时应用忙时策略。手动运行是人的明确意图，不做活动检查，
// 直接准入。自动触发在该流程达到继承后的并发上限时按 whenBusy 跳过或排队。
func busyOutcome(ctx context.Context, tx rowQuerier, route eventRoute, target automation.Subscription) (routeOutcome, error) {
	if strings.HasPrefix(route.source, "manual:") {
		return routeOutcome{}, nil
	}
	var whenBusy string
	var own int
	limits, err := readConcurrency(ctx, tx, route.workspace, defaultAutomationConcurrency)
	if err != nil {
		return routeOutcome{}, err
	}
	err = tx.QueryRow(ctx, `SELECT COALESCE(body->'definition'->'policy'->>'whenBusy',''),COALESCE((body->'definition'->'policy'->>'maxConcurrentRuns')::integer,0) FROM cowork_dag_revisions WHERE workspace_id=$1 AND definition_id=$2 AND revision=$3`, route.workspace, target.DefinitionID, target.Revision).Scan(&whenBusy, &own)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return routeOutcome{}, err
	}
	out, err := activeRunOutcome(ctx, tx, route.workspace, target.DefinitionID, limits.flowLimit(own))
	if err != nil || out != awaitingPreviousRun {
		return out, err
	}
	if whenBusy == "skip" {
		return routeOutcome{"skipped", "skipped_busy"}, nil
	}
	return out, nil
}

const (
	reasonNotFound            = "not_found"
	reasonWorkspaceCredential = "workspace_credential_required"
)

// routeError 把路由的结束状态映射为 Invoke 的错误。路由没有结束时返回 nil。
// rejected 按当时记下的原因返回，不再一律变成 invalid Cowork request。
func routeError(status, reason string) error {
	switch status {
	case "rejected":
		return rejectedRouteError(reason)
	case "skipped":
		return errFlowBusy
	default:
		return nil
	}
}

func rejectedRouteError(reason string) error {
	switch reason {
	case reasonNotFound:
		return ErrRevisionUnpublished
	case reasonWorkspaceCredential:
		return ErrModelCredential
	case "cowork.managed_agent_forbidden":
		return managedRefusal("managed_agent_forbidden", "", ErrForbidden)
	case "cowork.managed_agent_version_not_found":
		return managedRefusal("managed_agent_version_not_found", "", ErrNotFound)
	case "cowork.managed_agent_version_conflict":
		return managedRefusal("managed_agent_version_conflict", "", ErrConflict)
	case "cowork.managed_agent_not_usable":
		return managedRefusal("managed_agent_not_usable", "", ErrInvalid)
	default:
		return ErrInvalid
	}
}

// priorAdmission 在重放同一个 Idempotency-Key 时返回已经记下的拒绝。
// 同一次调用里新产生的拒绝仍由 routeError 返回原始原因。
func priorAdmission(receipt automation.EventReceipt) error {
	for _, route := range receipt.Routes {
		if route.Status == "rejected" && route.RunID == "" {
			return replayRefusal(route.Failure)
		}
	}
	return nil
}

type idempotencyRejected struct{ info string }

func (e *idempotencyRejected) Error() string { return e.info }

func (e *idempotencyRejected) Unwrap() error { return ErrIdempotencyRejected }

func replayRefusal(reason string) error {
	info := "同一 Idempotency-Key 的准入已被拒绝，请更换 Idempotency-Key 后再运行。"
	switch reason {
	case reasonNotFound:
		info = "同一 Idempotency-Key 已因修订尚未发布被拒绝，请发布后更换 Idempotency-Key 再运行。"
	case reasonWorkspaceCredential:
		info = "同一 Idempotency-Key 已因缺少 平台 Key 被拒绝，请配置密钥后更换 Idempotency-Key 再运行。"
	}
	return &idempotencyRejected{info: info}
}

// activeRunOutcome 用事务级 advisory lock 串行化同一定义的全部事件来源，
// 并在该流程达到继承后的并发上限时让路由等待。活动 Run 包括 queued、running 和 canceling；
// waiting 的 Run 不挡住触发。
func activeRunOutcome(ctx context.Context, tx rowQuerier, workspace, definitionID string, flowLimit int) (routeOutcome, error) {
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, workspace+":"+definitionID).Scan(&locked); err != nil {
		return routeOutcome{}, err
	}
	if !locked {
		return routeOutcome{"pending", "awaiting_admission"}, nil
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT count(*)>=$3 FROM cowork_dag_runs WHERE workspace_id=$1 AND body->>'definitionId'=$2 AND status IN ('queued','running','canceling')`, workspace, definitionID, flowLimit).Scan(&active); err != nil {
		return routeOutcome{}, err
	}
	if active {
		return awaitingPreviousRun, nil
	}
	return routeOutcome{}, nil
}

// startRun 在路由事务中读取源事件、映射输入并创建 Run。
// 准入拒绝以结果返回；其它错误让路由稍后重试。
func (q *EventQueue) startRun(ctx context.Context, tx pgx.Tx, route eventRoute, a admission) (automation.Run, routeOutcome, error) {
	event, err := readJSON[automation.Event](tx.QueryRow(ctx, `SELECT body FROM cowork_events WHERE workspace_id=$1 AND source=$2 AND id=$3`, route.workspace, route.source, route.eventID))
	if err != nil {
		return automation.Run{}, routeOutcome{}, err
	}
	// eventInputs 只以 ErrInvalid 报告映射失败。
	inputs, err := eventInputs(event, a.target)
	if errors.Is(err, ErrInvalid) {
		return automation.Run{}, routeOutcome{"rejected", "event_input_mapping_failed"}, nil
	}
	local := *q.Service
	local.Events = nil
	local.Store = eventRunStore{Store: q.Service.Store, tx: tx, event: event}
	t := a.target
	if t.Origin != nil && !strings.HasPrefix(route.source, "manual:") {
		return automation.Run{}, routeOutcome{"rejected", "untrusted_message_origin"}, nil
	}
	run, err := local.invokeDirect(ctx, a.principal, route.workspace, t.DefinitionID, t.Revision, inputs, route.id, t.Origin)
	if err != nil {
		return run, invocationOutcome(err, route, t), nil
	}
	return run, routeOutcome{}, nil
}

// invocationOutcome 把 Run 创建错误分为结构化拒绝、一般拒绝和可重试故障。
func invocationOutcome(err error, route eventRoute, target automation.Subscription) routeOutcome {
	var managedRefusal *ManagedAgentError
	if errors.As(err, &managedRefusal) && !errors.Is(err, ErrUnavailable) {
		return routeOutcome{"rejected", managedRefusal.Code}
	}
	var refusal *AdmissionError
	if errors.As(err, &refusal) && strings.TrimSpace(refusal.Code) != "" {
		return routeOutcome{"rejected", refusal.Code}
	}
	if errors.Is(err, ErrModelCredential) {
		return routeOutcome{"rejected", reasonWorkspaceCredential}
	}
	if errors.Is(err, ErrNotFound) {
		return routeOutcome{"rejected", reasonNotFound}
	}
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrConflict) {
		// The route only records the class of refusal, so without this the
		// operator has no way to tell a stale digest from a bad input.
		slog.Warn("Cowork event route rejected by admission", "workspaceId", route.workspace, "routeId", route.id, "subscriptionId", target.ID, "definitionId", target.DefinitionID, "revision", target.Revision, "reason", err.Error())
		return routeOutcome{"rejected", "admission_rejected"}
	}
	if errors.Is(err, ErrFlowMemoryUnavailable) {
		slog.Warn("Cowork event route deferred: flow memory unavailable", "workspaceId", route.workspace, "routeId", route.id, "subscriptionId", target.ID, "definitionId", target.DefinitionID, "revision", target.Revision, "reason", err.Error())
		return routeOutcome{"pending", reasonFlowMemoryUnavailable}
	}
	slog.Warn("Cowork event route deferred: execution service unavailable", "workspaceId", route.workspace, "routeId", route.id, "subscriptionId", target.ID, "definitionId", target.DefinitionID, "revision", target.Revision, "reason", err.Error())
	return routeOutcome{"pending", reasonExecutionUnavailable}
}

const (
	reasonExecutionUnavailable  = "execution_service_unavailable"
	reasonFlowMemoryUnavailable = "flow_memory_unavailable"
)

func unavailableRouteError(reason string) error {
	switch reason {
	case reasonFlowMemoryUnavailable:
		return ErrFlowMemoryUnavailable
	case reasonExecutionUnavailable, "identity_resolver_unavailable", "identity_service_unavailable":
		return fmt.Errorf("%w: %s", ErrUnavailable, reason)
	default:
		return nil
	}
}

type eventRunStore struct {
	Store
	tx    pgx.Tx
	event automation.Event
}

func (s eventRunStore) CreateRun(ctx context.Context, r automation.Run, key, digest string) (automation.Run, error) {
	r.EventID = s.event.ID
	r.CorrelationID = s.event.CorrelationID
	r.EventDepth = s.event.Depth
	r.Trigger = runTrigger(s.event)
	if err := lockRunManagedAgents(ctx, s.tx, r); err != nil {
		return r, err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	if _, err = s.tx.Exec(ctx, `INSERT INTO cowork_dag_runs(workspace_id,id,created_by,idempotency_key,request_digest,status,body) VALUES($1,$2,$3,$4,$5,$6,$7)`, r.WorkspaceID, r.ID, r.CreatedBy, key, digest, r.Status, raw); err != nil {
		return r, err
	}
	return r, insertRunCreatedEvent(ctx, s.tx, r)
}
