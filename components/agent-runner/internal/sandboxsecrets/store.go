package sandboxsecrets

import (
	"maps"
	"os"
	"slices"
	"sync"
)

var ProtectedEnvVars = []string{
	"FUSION_SANDBOX_DAEMON_TOKEN",
	"FUSION_PROJECT_MEMORY_TOKEN",
	"FUSION_DIAGNOSTIC_BOOTSTRAP_KEY",
	"FUSION_ARTIFACT_CONFIGURATION_SECRET",
}

var (
	mu     sync.RWMutex
	vault  map[string]string
	loaded bool
)

func Set(values map[string]string) {
	mu.Lock()
	defer mu.Unlock()
	vault = make(map[string]string, len(values))
	maps.Copy(vault, values)
	loaded = true
}

func Delete(key string) {
	mu.Lock()
	defer mu.Unlock()
	delete(vault, key)
}

func LookupEnv(key string) (string, bool) {
	mu.RLock()
	if loaded {
		v, ok := vault[key]
		mu.RUnlock()
		if ok || slices.Contains(ProtectedEnvVars, key) {
			return v, ok
		}
		return os.LookupEnv(key)
	}
	mu.RUnlock()
	return os.LookupEnv(key)
}
