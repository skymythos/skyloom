// Package credentialdelivery 执行凭据获取、交付和回执记录。
package credentialdelivery

import "context"

// Grant 是供应商返回的凭据及其远端版本。
type Grant struct {
	KeyID, Secret string
	Generation    int64
}

// Receipt 是不含明文的交付结果。
type Receipt struct {
	KeyID              string
	Generation         int64
	CredentialRevision uint64
}

// Stage 标识失败发生的阶段。
type Stage uint8

const (
	// StageAcquire 表示获取凭据失败。
	StageAcquire Stage = iota + 1
	// StageDeliver 表示交付凭据失败。
	StageDeliver
)

// Result 表示成功、失败或尚未完成的执行结果。
type Result struct {
	Receipt *Receipt
	Stage   Stage
	Err     error
}

// Workflow 描述供应商获取、交付及持久化回执的操作。
type Workflow struct {
	Acquire func(context.Context) (Grant, bool, error)
	Deliver func(context.Context, Grant) (uint64, error)
	Record  func(context.Context, Result) error
}

// Run 使用工作上下文执行发钥，并以独立回执上下文记录结果；返回记录操作的错误。
func Run(workCtx, receiptCtx context.Context, flow Workflow) error {
	grant, ready, err := flow.Acquire(workCtx)
	if err != nil {
		return flow.Record(receiptCtx, Result{Stage: StageAcquire, Err: err})
	}
	if !ready {
		return flow.Record(receiptCtx, Result{})
	}
	revision, err := flow.Deliver(workCtx, grant)
	if err != nil {
		return flow.Record(receiptCtx, Result{Stage: StageDeliver, Err: err})
	}
	return flow.Record(receiptCtx, Result{Receipt: &Receipt{KeyID: grant.KeyID, Generation: grant.Generation, CredentialRevision: revision}})
}
