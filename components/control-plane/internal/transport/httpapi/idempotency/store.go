package idempotency

import (
	"context"
	"errors"
	"net/http"
)

var (
	ErrConflict   = errors.New("idempotency key conflicts with another request")
	ErrInProgress = errors.New("idempotent request is still in progress")
)

type Identity struct {
	ActorID     string
	OperationID string
	Key         string
}

type Replay struct {
	Status      int
	ContentType string
	Body        []byte
}

type Store interface {
	Begin(context.Context, Identity, string) (*Replay, error)
	Complete(context.Context, Identity, string, Replay) error
}

const projectPurgePath = "/api/v1/chat/projects/purge"

var RetryProjectPurge = retryProjectPurge

// 项目永久删除由领域持久意图保证续作；HTTP 失败回执不能冻结后续同命令重试。
// 仍保留原请求摘要与成功回执，避免重试改变删除范围或重复执行已完成命令。
func retryProjectPurge(identity Identity, status int) bool {
	return identity.OperationID == projectPurgePath && status >= http.StatusBadRequest
}
