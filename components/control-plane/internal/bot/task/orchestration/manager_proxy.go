package remotetask

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func taskNetworkIntent() sandbox.NetworkIntent {
	return sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll}
}

func dependencyAuthorities(lock toolchain.Lock) map[string]struct{} {
	result := map[string]struct{}{}
	for _, raw := range lock.SourceProfile.Endpoints {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" {
			continue
		}
		port := parsed.Port()
		if port == "" {
			port = "443"
		}
		result[strings.ToLower(net.JoinHostPort(parsed.Hostname(), port))] = struct{}{}
	}
	return result
}

func jsonMarshalToolchain(lock toolchain.Lock) (string, error) {
	value, err := json.Marshal(lock)
	return string(value), err
}

func dependencySourceEnvironment(lock toolchain.Lock) []sandbox.EnvVar {
	values := []sandbox.EnvVar{{Name: "FUSION_DEPENDENCY_SOURCE_PROFILE", Value: lock.SourceProfile.ID}, {Name: "FUSION_DEPENDENCY_SOURCE_REVISION", Value: strconv.FormatUint(lock.SourceProfile.Revision, 10)}}
	for _, item := range []struct {
		name string
		kind toolchain.Kind
	}{
		{"GOPROXY", toolchain.Go}, {"PIP_INDEX_URL", toolchain.Python}, {"NPM_CONFIG_REGISTRY", toolchain.NodeJS},
		{"CARGO_REGISTRIES_CRATES_IO_INDEX", toolchain.Rust}, {"FUSION_MAVEN_REPOSITORY_URL", toolchain.Maven}, {"FUSION_GRADLE_REPOSITORY_URL", toolchain.Gradle},
	} {
		if endpoint := lock.SourceProfile.Endpoints[item.kind]; endpoint != "" {
			values = append(values, sandbox.EnvVar{Name: item.name, Value: endpoint})
		}
	}
	return values
}

func runtimeImageDigest(image string) string {
	_, digest, ok := strings.Cut(strings.TrimSpace(image), "@")
	if !ok || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(digest) {
		return ""
	}
	return digest
}
func toolchainRuntimeMatches(lock toolchain.Lock, digest string) bool {
	for _, component := range lock.Components {
		if component.RunnerImageDigest != digest {
			return false
		}
	}
	return true
}

func publicOpenSourceAuthority(authority string) bool {
	for _, allowed := range publicOpenSourceAuthorities {
		if strings.EqualFold(authority, allowed) {
			return true
		}
	}
	return false
}

func canonicalAuthority(parsed *url.URL) string {
	if parsed == nil {
		return ""
	}
	if parsed.Port() != "" {
		return parsed.Host
	}
	port := "443"
	if parsed.Scheme == "http" {
		port = "80"
	}
	return net.JoinHostPort(parsed.Hostname(), port)
}

func proxyCredentials(header string) (string, string, bool) {
	scheme, encoded, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return "", "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", "", false
	}
	user, password, ok := strings.Cut(string(decoded), ":")
	return user, password, ok && user != "" && password != ""
}

func (m *Manager) runnerToken(sandboxID string) string {
	return m.scopedToken(sandboxID, "runner")
}

func (m *Manager) sandboxGatewayToken(sandboxID string) string {
	return m.scopedToken(sandboxID, "sandbox-gateway")
}

func (m *Manager) gitProxyToken(sandboxID string) string {
	return m.scopedToken(sandboxID, "git-proxy")
}

func (m *Manager) publishConfig(git gitconnector.ResolvedCredential) PublishConfig {
	if strings.TrimSpace(git.Secret) == "" {
		return PublishConfig{}
	}
	return PublishConfig{
		GitToken:   git.Secret,
		Provider:   string(git.Provider),
		BaseURL:    git.BaseURL,
		APIBaseURL: git.APIBaseURL,
	}
}

func (m *Manager) llmEgressToken(sandboxID string) string {
	return m.scopedToken(sandboxID, "llm-egress")
}

func (m *Manager) mcpEgressToken(sandboxID, capabilityID string) string {
	return m.scopedToken(sandboxID, "mcp-egress:"+capabilityID)
}

func (m *Manager) remoteMCPForToken(record persistedRecord, sandboxID, token string) (sandbox.RemoteMCPLock, bool) {
	for _, remote := range record.CapabilityLock.RemoteMCP {
		if hmac.Equal([]byte(token), []byte(m.mcpEgressToken(sandboxID, remote.ID))) {
			return remote, true
		}
	}
	return sandbox.RemoteMCPLock{}, false
}

func (m *Manager) scopedToken(sandboxID, scope string) string {
	mac := hmac.New(sha256.New, m.tokenKey)
	_, _ = mac.Write([]byte(scope + ":" + sandboxID))
	return hex.EncodeToString(mac.Sum(nil))
}

func randomID(prefix string) (string, error) {
	value := make([]byte, 8)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate sandbox ID: %w", err)
	}
	return prefix + hex.EncodeToString(value), nil
}
