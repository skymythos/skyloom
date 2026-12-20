// Package diagnosticexecution 持久受理诊断源码与终态；正文仅进入私有对象存储。
package diagnosticexecution

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

var (
	ErrInvalid   = errors.New("invalid diagnostic artifact")
	ErrConflict  = errors.New("diagnostic artifact digest conflict")
	ErrNotFound  = errors.New("diagnostic artifact not found")
	ErrDenied    = errors.New("diagnostic artifact access denied")
	ErrLeaseLost = errors.New("diagnostic learning lease lost")
)

const MaxBodyBytes = 4 << 20

// Scope 只保留可信身份与资源绑定，不保存模型配置、查询凭据或问题正文。
type Scope struct {
	UserID       string                   `json:"userId"`
	DelegationID string                   `json:"delegationId"`
	ContextID    string                   `json:"contextId"`
	Target       sandboxdiagnostic.Target `json:"target"`
	Origin       sandboxdiagnostic.Origin `json:"origin"`
}

// Receipt 的受理事实由元数据唯一约束决定，BodyRef 仅在控制面内部使用。
type Receipt struct {
	ID          string `json:"id"`
	Scope       Scope  `json:"scope"`
	ExecutionID string `json:"executionId"`
	Phase       string `json:"phase"`
	Digest      string `json:"digest"`
	BodyRef     string `json:"-"`
	State       string `json:"state"`
	// Outcome 是原始执行结果；只有 accepted 时固定 unknown，不能推断脚本成功或失败。
	Outcome       string    `json:"outcome"`
	Ready         bool      `json:"ready"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
	LearningState string    `json:"learningState"`
	LeaseToken    string    `json:"-"`
	LeaseUntil    time.Time `json:"-"`
}

// BodyStore 与现有 SourceObjectStore 结构兼容，删除端口使保留期限可落实。
type BodyStore interface {
	Put(context.Context, string, []byte, string) (string, error)
	Get(context.Context, string, int64) ([]byte, error)
	Delete(context.Context, string) error
}

// Repository 只持久化元数据，Insert 相同 ID/digest 幂等，不同 digest 必须拒绝。
type Repository interface {
	Insert(context.Context, Receipt) (Receipt, error)
	MarkReady(context.Context, string, string, time.Time) (Receipt, error)
	Get(context.Context, string) (Receipt, error)
	List(context.Context, Scope, string, int) ([]Receipt, error)
	ForOrigin(context.Context, OriginQuery) ([]Receipt, error)
	ClaimPending(context.Context, string, time.Time, time.Time, int) ([]Receipt, error)
	FinishLearning(context.Context, string, string, time.Time, string) error
	Expired(context.Context, time.Time, int) ([]Receipt, error)
	Delete(context.Context, string) error
	Revoke(context.Context, Scope) error
}

var ExecutionOutcome = executionOutcome

func executionOutcome(receipt Receipt) string {
	if receipt.Phase == "accepted" || !receipt.Ready {
		return "unknown"
	}
	return receipt.State
}

// ScopeOf 从 Worker 绑定的请求提取持久范围，绝不复制凭据。
func ScopeOf(request sandboxdiagnostic.Request) Scope {
	scope := Scope{UserID: request.UserID, DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target}
	if request.Origin != nil {
		scope.Origin = *request.Origin
	}
	return scope
}
