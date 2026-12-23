// Package storage 为 Gateway 连接及 OAuth 状态提供加密、带版本的持久化边界。
package storage

import (
	"context"
	"encoding/json"
	"errors"
)

var ErrNotFound = errors.New("gateway record not found")
var ErrConflict = errors.New("gateway record revision conflict")

type Record struct {
	Version uint64
	Value   json.RawMessage
}

// Store 的 Put 使用 CAS：expected=0 仅创建，其余值必须等于当前版本。
// 例如 Put(k,v,2) 成功后版本为 3；并发撤权后用旧版本写入返回 ErrConflict。
type Store interface {
	Get(context.Context, string) (Record, error)
	Put(context.Context, string, json.RawMessage, uint64) error
}
