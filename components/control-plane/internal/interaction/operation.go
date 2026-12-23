// Package interaction 协调已授权交互的持久意图与结果核对；业务决定仍由来源负责。
package interaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalid     = errors.New("interaction invalid input")
	ErrNotFound    = errors.New("interaction not found")
	ErrConflict    = errors.New("interaction idempotency conflict")
	ErrForbidden   = errors.New("interaction forbidden")
	ErrUnavailable = errors.New("interaction source unavailable")
	ErrLeaseLost   = errors.New("interaction lease lost")
)

// Scope 必须从可信入口构造，不能使用客户端声明的 actor。
type Scope struct{ WorkspaceID, ActorUserID string }

type State string

const (
	Accepted    State = "accepted"
	Executing   State = "executing"
	Reconciling State = "reconciling"
	Confirmed   State = "confirmed"
	Rejected    State = "rejected"
)

type DispatchPhase string

const (
	Unattempted     DispatchPhase = "unattempted"
	MayHaveBeenSent DispatchPhase = "may_have_been_sent"
)

// Intent 是一个不可变用户意图。V1 仅支持文本字段；新增输入种类须升级 schema。
type Intent struct {
	Scope
	IdempotencyKey string
	ItemID         string
	RequestVersion string
	ActionID       string
	Inputs         map[string]string
}

// PreparedAction 由来源验证后冻结，不保存凭据。Payload 包含原业务的类型化前置条件。
type PreparedAction struct {
	SchemaVersion int
	Payload       json.RawMessage
}

type Operation struct {
	Intent
	ID               string
	SourceKind       string
	Fingerprint      string
	CanonicalVersion int
	PreparedAction
	SourceCommandKey string
	State            State
	DispatchPhase    DispatchPhase
	Outcome          json.RawMessage
	FailureCode      string
	LeaseToken       string
	LeaseUntil       *time.Time
	Attempts         int
	AcceptedAt       time.Time
	UpdatedAt        time.Time
	ResolvedAt       *time.Time
}

// Receipt 不暴露输入、来源命令或其它渠道的身份信息。
type Receipt struct {
	OperationID     string          `json:"operationId"`
	ItemID          string          `json:"itemId"`
	RequestVersion  string          `json:"requestVersion"`
	ActionID        string          `json:"actionId"`
	State           State           `json:"state"`
	DomainOutcome   json.RawMessage `json:"domainOutcome,omitempty"`
	FailureCode     string          `json:"failureCode,omitempty"`
	AcceptedAt      time.Time       `json:"acceptedAt"`
	ResolvedAt      *time.Time      `json:"resolvedAt,omitempty"`
	NextPollAfterMS int             `json:"nextPollAfterMs,omitempty"`
}

func (op Operation) Receipt() Receipt {
	poll := 2000
	if op.State == Confirmed || op.State == Rejected {
		poll = 0
	}
	return Receipt{op.ID, op.ItemID, op.RequestVersion, op.ActionID, op.State, op.Outcome, op.FailureCode, op.AcceptedAt, op.ResolvedAt, poll}
}

// Store 的每个变更都是原子操作；租约 token 与数据库时间共同隔离过期工作者。
type Store interface {
	Accept(context.Context, Operation) (Operation, error)
	Lookup(context.Context, Scope, string) (Operation, error)
	Get(context.Context, Scope, string) (Operation, error)
	Claim(context.Context, time.Duration) (Operation, error)
	MarkDispatched(context.Context, Operation) (Operation, error)
	Finish(context.Context, Operation, Resolution) error
	Defer(context.Context, Operation, string, time.Duration) error
}

type Resolution struct {
	State       State
	Outcome     json.RawMessage
	FailureCode string
}

type LookupState string

const (
	OutcomeConfirmed  LookupState = "confirmed"
	OutcomeRejected   LookupState = "rejected"
	OutcomeProcessing LookupState = "processing"
	OutcomeNotFound   LookupState = "not_found"
	OutcomeUnknown    LookupState = "unknown"
)

type LookupResult struct {
	State      LookupState
	Resolution Resolution
	// ReplaySafe 仅能用于 not_found，须有来源持久原子去重和仍有效的保留期证据。
	// unknown（包括源端派发结果未知）永远不重放，即使此标志为 true。
	ReplaySafe bool
}

// Source 持有实际业务的验证、权限与命令合同。Apply 必须在业务提交点重新校验权限和版本；
// Lookup 只读且使用服务端最小结果权限，用户撤权后仍可核对已发送命令。
type Source interface {
	Prepare(context.Context, Intent) (PreparedAction, error)
	Authorize(context.Context, Operation) error
	Apply(context.Context, Operation) (Resolution, error)
	Lookup(context.Context, Operation) (LookupResult, error)
}

// ResultReconciler 在来源已确认后补齐本地投影；必须按原命令幂等，不能再次执行业务决定。
type ResultReconciler interface {
	ReconcileResult(context.Context, Operation, Resolution) error
}

// ReceiptAuthorizer 校验当前主体资格；Store 再强制限定 workspace 与原操作者。
type ReceiptAuthorizer func(context.Context, Scope) error

type Service struct {
	store     Store
	sources   map[string]Source
	authorize ReceiptAuthorizer
}

func NewService(store Store, sources map[string]Source, authorize ReceiptAuthorizer) (*Service, error) {
	if store == nil || authorize == nil || len(sources) == 0 {
		return nil, ErrInvalid
	}
	copySources := make(map[string]Source, len(sources))
	for kind, source := range sources {
		if !validText(kind, 100) || source == nil {
			return nil, ErrInvalid
		}
		copySources[kind] = source
	}
	return &Service{store: store, sources: copySources, authorize: authorize}, nil
}

// Submit 的 sourceKind 由可信事项路由提供；HTTP 不能凭提交正文选择业务来源。
// 同键查找先于来源有效性检查，已完成事项仍能找回回执，但不绕过当前身份校验。
func (s *Service) Submit(ctx context.Context, sourceKind string, intent Intent) (Receipt, error) {
	fingerprint, err := intentFingerprint(sourceKind, intent)
	if err != nil {
		return Receipt{}, err
	}
	if err = s.authorize(ctx, intent.Scope); err != nil {
		return Receipt{}, err
	}
	existing, err := s.store.Lookup(ctx, intent.Scope, intent.IdempotencyKey)
	if err == nil {
		if existing.Fingerprint != fingerprint {
			return Receipt{}, ErrConflict
		}
		return existing.Receipt(), nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Receipt{}, err
	}
	source, ok := s.sources[sourceKind]
	if !ok {
		return Receipt{}, ErrUnavailable
	}
	prepared, err := source.Prepare(ctx, intent)
	if err != nil {
		// 另一渠道可能在首次查找之后受理并推进来源；校验失效不能掩盖同键回执。
		existing, lookupErr := s.store.Lookup(ctx, intent.Scope, intent.IdempotencyKey)
		if lookupErr == nil {
			if existing.Fingerprint != fingerprint {
				return Receipt{}, ErrConflict
			}
			return existing.Receipt(), nil
		}
		if !errors.Is(lookupErr, ErrNotFound) {
			return Receipt{}, lookupErr
		}
		return Receipt{}, err
	}
	if prepared.SchemaVersion <= 0 || !validPayload(prepared.Payload) {
		return Receipt{}, ErrInvalid
	}
	op, err := s.store.Accept(ctx, Operation{Intent: intent, SourceKind: sourceKind, Fingerprint: fingerprint, CanonicalVersion: 1, PreparedAction: prepared})
	if err != nil {
		return Receipt{}, err
	}
	return op.Receipt(), nil
}

func (s *Service) Get(ctx context.Context, scope Scope, id string) (Receipt, error) {
	if !validScope(scope) || !validText(id, 200) {
		return Receipt{}, ErrInvalid
	}
	if err := s.authorize(ctx, scope); err != nil {
		return Receipt{}, err
	}
	op, err := s.store.Get(ctx, scope, id)
	if err != nil {
		return Receipt{}, err
	}
	return op.Receipt(), nil
}
func (s *Service) Lookup(ctx context.Context, scope Scope, key string) (Receipt, error) {
	if !validScope(scope) || !validText(key, 200) {
		return Receipt{}, ErrInvalid
	}
	if err := s.authorize(ctx, scope); err != nil {
		return Receipt{}, err
	}
	op, err := s.store.Lookup(ctx, scope, key)
	if err != nil {
		return Receipt{}, err
	}
	return op.Receipt(), nil
}

func validText(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= max && !strings.ContainsRune(s, '\x00')
}
func validScope(s Scope) bool { return validText(s.WorkspaceID, 200) && validText(s.ActorUserID, 200) }
func validPayload(raw json.RawMessage) bool {
	return len(raw) > 0 && len(raw) <= 64*1024 && json.Valid(raw) && strings.TrimSpace(string(raw)) != "null"
}
func intentFingerprint(kind string, i Intent) (string, error) {
	if !validScope(i.Scope) || !validText(kind, 100) || !validText(i.IdempotencyKey, 200) || !validText(i.ItemID, 200) || !validText(i.RequestVersion, 4096) || !validText(i.ActionID, 200) || len(i.Inputs) > 32 {
		return "", ErrInvalid
	}
	for key, value := range i.Inputs {
		if !validText(key, 100) || len(value) > 32768 || strings.ContainsRune(value, '\x00') {
			return "", ErrInvalid
		}
	}
	// 固定版本、字段集合及排序编码，nil/空输入统一；不将后台准备结果加入用户意图指纹。
	inputs := i.Inputs
	if inputs == nil {
		inputs = map[string]string{}
	}
	raw, err := json.Marshal(struct {
		Version                                         int
		Source, Workspace, Actor, Item, Request, Action string
		Inputs                                          map[string]string
	}{1, kind, i.WorkspaceID, i.ActorUserID, i.ItemID, i.RequestVersion, i.ActionID, inputs})
	if err != nil || len(raw) > 64*1024 {
		return "", ErrInvalid
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
