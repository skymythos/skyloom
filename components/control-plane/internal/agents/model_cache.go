package agentsservice

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// workerModelsTTL 是 Worker 模型列表在进程内的缓存时间。
const workerModelsTTL = 60 * time.Second

// workerModelsLoadTimeout 限制后台 Worker 调用的时间。
// 后台调用不跟随请求取消，所以必须有自己的期限，否则卡住的 Worker 会让该工作区的列表一直不可用。
const workerModelsLoadTimeout = 10 * time.Second

// modelCache 按工作区缓存 Worker 的模型列表。
// 同一工作区的并发读取合并成一次 Worker 调用，失败的结果不缓存。
// 零值可用。
type modelCache struct {
	mu      sync.Mutex
	entries map[string]modelEntry
	flights map[string]*modelFlight
	now     func() time.Time
	// timeout 是后台调用的期限；零值使用 workerModelsLoadTimeout。
	timeout time.Duration
}

type modelEntry struct {
	models  []WorkerModel
	expires time.Time
}

// modelFlight 是一次正在进行的 Worker 调用，等待者共用它的结果。
type modelFlight struct {
	done   chan struct{}
	models []WorkerModel
	err    error
}

// modelCacheInit 保护 Service.models 的首次创建。临界区只有一次赋值。
var modelCacheInit sync.Mutex

func (s *Service) modelCache() *modelCache {
	modelCacheInit.Lock()
	defer modelCacheInit.Unlock()
	if s.models == nil {
		s.models = &modelCache{}
	}
	return s.models
}

func (c *modelCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// get 返回缓存的模型列表；缓存缺失或过期时调用 load，并合并并发调用。
// 等待者按自己的 ctx 退出，发起调用的请求取消不会让其他等待者失败。
func (c *modelCache) get(ctx context.Context, workspace string, load func(context.Context) ([]WorkerModel, error)) ([]WorkerModel, error) {
	c.mu.Lock()
	if entry, ok := c.entries[workspace]; ok && c.clock().Before(entry.expires) {
		c.mu.Unlock()
		return slices.Clone(entry.models), nil
	}
	flight, running := c.flights[workspace]
	if !running {
		flight = &modelFlight{done: make(chan struct{})}
		if c.flights == nil {
			c.flights = map[string]*modelFlight{}
		}
		c.flights[workspace] = flight
		go safego.Run("agents.model_cache_load", func() { c.run(context.WithoutCancel(ctx), workspace, flight, load) })
	}
	c.mu.Unlock()
	select {
	case <-flight.done:
		return slices.Clone(flight.models), flight.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *modelCache) run(ctx context.Context, workspace string, flight *modelFlight, load func(context.Context) ([]WorkerModel, error)) {
	timeout := c.timeout
	if timeout <= 0 {
		timeout = workerModelsLoadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	flight.models, flight.err = load(ctx)
	c.mu.Lock()
	delete(c.flights, workspace)
	if flight.err == nil {
		if c.entries == nil {
			c.entries = map[string]modelEntry{}
		}
		c.entries[workspace] = modelEntry{models: flight.models, expires: c.clock().Add(workerModelsTTL)}
	}
	c.mu.Unlock()
	close(flight.done)
}
