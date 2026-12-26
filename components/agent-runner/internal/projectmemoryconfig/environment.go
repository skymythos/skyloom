package projectmemoryconfig

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsecrets"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

func FromEnvironment() (projectmemory.Backend, error) {
	endpoint := strings.TrimSpace(os.Getenv("FUSION_PROJECT_MEMORY_URL"))
	tokenFile := strings.TrimSpace(os.Getenv("FUSION_PROJECT_MEMORY_TOKEN_FILE"))
	rawTokenFromEnv, tokenEnvConfigured := sandboxsecrets.LookupEnv("FUSION_PROJECT_MEMORY_TOKEN")
	tokenFromEnv := strings.TrimSpace(rawTokenFromEnv)
	tokenEnvSet := tokenEnvConfigured && tokenFromEnv != ""
	if _, osPresent := os.LookupEnv("FUSION_PROJECT_MEMORY_TOKEN"); osPresent {
		if err := os.Unsetenv("FUSION_PROJECT_MEMORY_TOKEN"); err != nil {
			return nil, fmt.Errorf("clear Project Memory service token: %w", err)
		}
	}
	if endpoint == "" || (tokenFile == "" && !tokenEnvSet) || (tokenFile != "" && tokenEnvSet) {
		return nil, errors.New("FUSION_PROJECT_MEMORY_URL and exactly one Project Memory token source must be configured together")
	}
	token := tokenFromEnv
	if tokenFile != "" {
		info, err := os.Stat(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("stat Project Memory service token: %w", err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return nil, errors.New("Project Memory service token must be a private regular file")
		}
		raw, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("read Project Memory service token: %w", err)
		}
		token = strings.TrimSpace(string(raw))
	}
	backend, err := projectmemory.NewHTTPBackend(projectmemory.HTTPConfig{Endpoint: endpoint, Token: token})
	if err != nil {
		return nil, fmt.Errorf("configure Project Memory backend: %w", err)
	}
	return backend, nil
}
