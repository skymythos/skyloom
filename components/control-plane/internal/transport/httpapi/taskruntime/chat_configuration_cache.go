package taskruntime

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

// 缓存只属于 Handler；最多保留 128 个身份/工作区/环境快照，闲置 30 分钟淘汰。
// 请求重新授权、读取目录及模型版本后才可命中；CLI 安装变化由 refresh 发现。
// 同作用域同版本请求合并，创建请求拥有探测生命周期，取消后所有 worker 回收再通知等待者。
type chatConfigurationCache struct {
	mu      sync.Mutex
	entries map[string]*configurationCacheEntry
	probes  chan struct{}
}

type configurationCacheEntry struct {
	key     string
	data    []byte
	used    time.Time
	pending *configurationDiscovery
}

type configurationDiscovery struct {
	done chan struct{}
	data []byte
	err  error
}

func newChatConfigurationCache() *chatConfigurationCache {
	return &chatConfigurationCache{entries: make(map[string]*configurationCacheEntry), probes: make(chan struct{}, 2)}
}

type configurationRead struct {
	entry   *configurationCacheEntry
	pending *configurationDiscovery
	data    []byte
	owner   bool
}

func (c *chatConfigurationCache) read(ctx context.Context, scope, key string, refresh bool, discover func() (chatConfiguration, error)) (chatConfiguration, error) {
	read, err := c.begin(scope, key, refresh)
	if err != nil {
		return chatConfiguration{}, err
	}
	if read.data != nil {
		return decodeConfiguration(read.data)
	}
	if !read.owner {
		return awaitConfiguration(ctx, read.pending)
	}
	value, err := discover()
	var data []byte
	if err == nil {
		data, err = json.Marshal(value)
	}
	c.mu.Lock()
	if err == nil {
		read.entry.data = data
	}
	read.entry.pending = nil
	read.pending.data, read.pending.err = data, err
	close(read.pending.done)
	c.mu.Unlock()
	return awaitConfiguration(ctx, read.pending)
}

func (c *chatConfigurationCache) begin(scope, key string, refresh bool) (configurationRead, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evict(time.Now())
	entry := c.entries[scope]
	if entry == nil || entry.key != key {
		if entry == nil && !c.makeRoom() {
			return configurationRead{}, workspaceagent.ErrCapabilityUnavailable
		}
		entry = &configurationCacheEntry{key: key}
		c.entries[scope] = entry
	}
	entry.used = time.Now()
	if entry.pending != nil {
		return configurationRead{pending: entry.pending}, nil
	}
	if !refresh && entry.data != nil {
		return configurationRead{data: entry.data}, nil
	}
	pending := &configurationDiscovery{done: make(chan struct{})}
	entry.pending = pending
	return configurationRead{entry: entry, pending: pending, owner: true}, nil
}

func (c *chatConfigurationCache) evict(now time.Time) {
	for scope, entry := range c.entries {
		if entry.pending == nil && now.Sub(entry.used) > 30*time.Minute {
			delete(c.entries, scope)
		}
	}
}

func (c *chatConfigurationCache) makeRoom() bool {
	if len(c.entries) < 128 {
		return true
	}
	oldestScope := ""
	var oldest time.Time
	for scope, entry := range c.entries {
		if entry.pending == nil && (oldest.IsZero() || entry.used.Before(oldest)) {
			oldestScope, oldest = scope, entry.used
		}
	}
	if oldestScope == "" {
		return false
	}
	delete(c.entries, oldestScope)
	return true
}

func awaitConfiguration(ctx context.Context, pending *configurationDiscovery) (chatConfiguration, error) {
	select {
	case <-ctx.Done():
		return chatConfiguration{}, ctx.Err()
	case <-pending.done:
		if pending.err != nil {
			return chatConfiguration{}, pending.err
		}
		return decodeConfiguration(pending.data)
	}
}

func decodeConfiguration(data []byte) (chatConfiguration, error) {
	var value chatConfiguration
	err := json.Unmarshal(data, &value)
	return value, err
}
