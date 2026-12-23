package storage

import (
	"context"
	"encoding/json"
	"sync"
)

// Memory 仅用于测试；生产入口必须配置 PostgreSQL 和加密密钥。
type Memory struct {
	mu      sync.Mutex
	records map[string]Record
}

func NewMemory() *Memory { return &Memory{records: map[string]Record{}} }

func (m *Memory) Get(ctx context.Context, key string) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records[key]
	if !ok {
		return Record{}, ErrNotFound
	}
	r.Value = append(json.RawMessage(nil), r.Value...)
	return r, nil
}

func (m *Memory) Put(ctx context.Context, key string, value json.RawMessage, expected uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.records[key].Version != expected {
		return ErrConflict
	}
	m.records[key] = Record{Version: expected + 1, Value: append(json.RawMessage(nil), value...)}
	return nil
}
