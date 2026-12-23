// Package recovery 持久化产品发起的恢复意图；节点与 Attempt 的权威仍在 Runner。
package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrConflict  = errors.New("recovery command conflict")
	ErrNotFound  = errors.New("recovery command not found")
	ErrPending   = errors.New("recovery command pending")
	ErrLeaseLost = errors.New("recovery command lease lost")
	ErrRejected  = errors.New("recovery command rejected")
)

type Key struct {
	WorkspaceID string
	Kind        string
	RunID       string
	CommandID   string
}

// Command 只保存恢复意图和引用。Payload 不得包含 Git、MCP 或环境凭据。
// ExpectedGeneration 在首次接受时固定；重试仍向同一代次、同一命令提交。
type Command struct {
	Key
	ActorID            string
	ExpectedGeneration uint64
	Payload            json.RawMessage
	Fingerprint        string
	Status             string
	Receipt            json.RawMessage
	Failure            string
	LeaseToken         string
}

// Store 将接受、领取及回执提交作为完整原子动作。
// 已过期的领取者不能提交；重复命令只读取原意图，不制造新的恢复代次。
type Store interface {
	Accept(context.Context, Command) (Command, error)
	Get(context.Context, Key) (Command, error)
	Active(context.Context, Key) (bool, error)
	Pending(context.Context, string, int) ([]Command, error)
	Claim(context.Context, Key, time.Duration) (Command, error)
	Complete(context.Context, Command, json.RawMessage, string) error
	Retry(context.Context, Command) error
}

// Fingerprint 只基于调用者意图；期望代次由首次 Accept 固定，不受网络重试时
// 已推进的产品投影影响。相同 key 改正文或操作者会被拒绝。
func Fingerprint(actor string, payload json.RawMessage) string {
	body, _ := json.Marshal(struct {
		Actor   string
		Payload json.RawMessage
	}{actor, payload})
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

type Outcome struct {
	Receipt json.RawMessage
	// Failure 为可持久的机器码。临时故障使用 error 返回，禁止记录原始凭据错误。
	Failure string
}

// Execute 先取得有期限的写入权，再用固定 CommandID 调用支持持久幂等的 Runner。
// Runner 完成但网络/本地提交失败 → 保留 pending；后台重试同一命令读取其回执。
// 它不将超时当作“没有执行”，也不为调用方创建新 Attempt。
func Execute(ctx context.Context, store Store, key Key, invoke func(context.Context, Command) (Outcome, error)) (Command, error) {
	command, err := store.Claim(ctx, key, 45*time.Second)
	if err != nil {
		return Command{}, err
	}
	if command.Status == "applied" {
		return command, nil
	}
	if command.Status == "rejected" {
		return command, ErrRejected
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	outcome, err := invoke(callCtx, command)
	cancel()
	if err != nil {
		// 请求取消不应使租约永久占用；失去清理机会时到期后仍可接管。
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer releaseCancel()
		if releaseErr := store.Retry(releaseCtx, command); releaseErr != nil {
			return command, errors.Join(err, releaseErr)
		}
		return command, err
	}
	if err = store.Complete(ctx, command, outcome.Receipt, outcome.Failure); err != nil {
		return command, err
	}
	command.Receipt, command.Failure, command.Status = outcome.Receipt, outcome.Failure, "applied"
	if outcome.Failure != "" {
		command.Status = "rejected"
		return command, ErrRejected
	}
	return command, nil
}
