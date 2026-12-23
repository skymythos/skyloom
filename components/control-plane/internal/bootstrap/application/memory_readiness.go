package application

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// memoryRuntimeEnabled 解析原生记忆引擎开关，未设置时默认开启（"true"），非法值显式阻断启动。
func memoryRuntimeEnabled() (bool, error) {
	switch strings.TrimSpace(os.Getenv("FUSION_MEMORY_ENABLED")) {
	case "", "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, failStartup(1, "configure native memory runtime", errors.New("FUSION_MEMORY_ENABLED must be true or false"))
	}
}

type memoryReadiness struct {
	primary readinessChecker
	enabled bool
	store   store.Store
}

func (c memoryReadiness) Ready(ctx context.Context) error {
	if c.primary == nil {
		return errors.New("sandbox runtime is unavailable")
	}
	if err := c.primary.Ready(ctx); err != nil {
		return err
	}
	if !c.enabled {
		return nil
	}
	return checkMemoryStoreHealth(ctx, c.store)
}

func checkMemoryStoreHealth(ctx context.Context, s store.Store) error {
	if s == nil {
		return errors.New("memory store is unavailable")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	if err := s.Health(probeCtx); err != nil {
		return errors.New("memory store health check failed")
	}
	return nil
}
