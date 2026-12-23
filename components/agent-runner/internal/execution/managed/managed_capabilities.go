package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func managedArtifactPayload(request managedrole.StartRequest, addresses map[string]string) (artifactruntime.Payload, error) {
	payload := artifactruntime.Payload{EnvironmentID: artifactruntime.DefaultEnvironmentID}
	for _, server := range request.Capabilities.RemoteMCP {
		headers := map[string]string{}
		for header, env := range server.CredentialHeaders {
			if value := request.MCPSecrets[server.ID][env]; value != "" {
				headers[header] = value
			}
		}
		content, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{server.ServerName: map[string]any{"url": addresses[server.ID], "headers": headers}}})
		sum := sha256.Sum256(content)
		payload.Configurations = append(payload.Configurations, artifactruntime.Configuration{
			Binding:    artifactruntime.Binding{Kind: "mcp", ID: server.ID, Version: server.Version, TemplateVersion: "managed-role-v1"},
			SnapshotID: server.ID + "@" + server.Version,
			Digest:     hex.EncodeToString(sum[:]),
			Content:    content,
		})
	}
	if err := appendManagedStdioPayload(&payload, request); err != nil {
		return artifactruntime.Payload{}, err
	}
	return payload, nil
}

func (e *supervisorManagedEngine) materializeSkills(ctx context.Context, runtimeRoot string, request managedrole.StartRequest) error {
	home := filepath.Join(runtimeRoot, "worknodes", managedWorkNodeID, "agent-home")
	return e.materializeMemberSkills(ctx, runtimeRoot, home, request)
}

func (e *supervisorManagedEngine) materializeMemberSkills(ctx context.Context, runtimeRoot, home string, request managedrole.StartRequest) error {
	for _, skill := range request.Capabilities.Skills {
		if err := e.materializeSingleSkill(ctx, runtimeRoot, home, request.CapabilityDownloadToken, skill); err != nil {
			return err
		}
	}
	return nil
}

func (e *supervisorManagedEngine) materializeSingleSkill(ctx context.Context, runtimeRoot, home, token string, skill runnerv1.SkillBundleLock) error {
	if !validManagedSkillName(skill.SkillName) {
		return errors.New("invalid managed Skill name")
	}
	body, err := e.downloadSkillBundle(ctx, token, skill)
	if err != nil {
		return err
	}
	skillsDir := filepath.Join(runtimeRoot, "capabilities", "skills")
	skillsRoot, err := openManagedSkillHome(skillsDir)
	if err != nil {
		return err
	}
	defer func() { _ = skillsRoot.Close() }()
	if err := ensureExtractedSkillBundle(skillsRoot, skillsDir, skill, body); err != nil {
		return err
	}
	entryPath := filepath.Join(skill.SkillName, filepath.FromSlash(skill.EntryPoint))
	if info, statErr := skillsRoot.Stat(entryPath); statErr != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("skill %s entry point unavailable", skill.ID)
	}
	return linkManagedSkillHomes(home, skill.ID, skill.SkillName, filepath.Join(skillsDir, skill.SkillName))
}

func (e *supervisorManagedEngine) downloadSkillBundle(ctx context.Context, token string, skill runnerv1.SkillBundleLock) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, skill.DownloadURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := e.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	body, readErr := ioReadLimited(response.Body, skillbundle.DefaultMaxTotalBytes)
	_ = response.Body.Close()
	if readErr != nil || response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download Skill %s failed", skill.ID)
	}
	sum := sha256.Sum256(body)
	if "sha256:"+hex.EncodeToString(sum[:]) != skill.Digest {
		return nil, fmt.Errorf("skill %s digest mismatch", skill.ID)
	}
	return body, nil
}

func ensureExtractedSkillBundle(skillsRoot *os.Root, skillsDir string, skill runnerv1.SkillBundleLock, body []byte) error {
	marker := filepath.Join(skill.SkillName, ".fusion-digest")
	existing, err := skillsRoot.ReadFile(marker)
	if err == nil {
		if strings.TrimSpace(string(existing)) != skill.Digest {
			return fmt.Errorf("skill %s existing bundle digest changed", skill.ID)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := resetSkillDestination(skillsRoot, skill.SkillName, skill.ID); err != nil {
		return err
	}
	return extractSkillBundleAtomic(skillsRoot, skillsDir, skill.SkillName, skill.Digest, body)
}

func resetSkillDestination(skillsRoot *os.Root, skillName, skillID string) error {
	info, err := skillsRoot.Lstat(skillName)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("skill %s destination is not a managed directory", skillID)
	}
	return skillsRoot.RemoveAll(skillName)
}

func extractSkillBundleAtomic(skillsRoot *os.Root, skillsDir, skillName, digest string, body []byte) error {
	temporary, err := os.MkdirTemp(skillsDir, ".skill-")
	if err != nil {
		return err
	}
	tempName := filepath.Base(temporary)
	compiler, compileErr := skillbundle.New(skillbundle.DefaultLimits)
	if compileErr == nil {
		_, compileErr = compiler.Extract(body, temporary)
	}
	if compileErr == nil {
		compileErr = skillsRoot.WriteFile(filepath.Join(tempName, ".fusion-digest"), []byte(digest+"\n"), 0o600)
	}
	if compileErr == nil {
		compileErr = skillsRoot.Rename(tempName, skillName)
	}
	if compileErr != nil {
		_ = skillsRoot.RemoveAll(tempName)
		return compileErr
	}
	return nil
}

func ioReadLimited(body io.Reader, limit int64) ([]byte, error) {
	value, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err == nil && int64(len(value)) > limit {
		err = errors.New("skill bundle exceeds limit")
	}
	return value, err
}

func (e *supervisorManagedEngine) startMCPProxies(ctx context.Context, request managedrole.StartRequest) (map[string]string, func(), error) {
	addresses := make(map[string]string, len(request.Capabilities.RemoteMCP))
	waits := make([]<-chan struct{}, 0, len(request.Capabilities.RemoteMCP))
	waitProxies := makeProxyWaiter(&waits)
	for _, server := range request.Capabilities.RemoteMCP {
		address, exited, err := e.startSingleMCPProxy(ctx, server, request.MCPSecrets[server.ID])
		if err != nil {
			if exited != nil {
				waits = append(waits, exited)
			}
			return nil, waitProxies, err
		}
		waits = append(waits, exited)
		addresses[server.ID] = "http://" + address + server.EndpointPath
	}
	return addresses, waitProxies, nil
}

func makeProxyWaiter(waits *[]<-chan struct{}) func() {
	var waitOnce sync.Once
	proxiesDone := make(chan struct{})
	return func() {
		waitOnce.Do(func() {
			for _, exited := range *waits {
				<-exited
			}
			close(proxiesDone)
		})
		<-proxiesDone
	}
}

func defaultMCPProxyCommand(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "/app/fusion-mcp-proxy")
}

func (e *supervisorManagedEngine) startSingleMCPProxy(ctx context.Context, server runnerv1.RemoteMCPLock, secrets map[string]string) (string, <-chan struct{}, error) {
	address, err := reserveLoopbackAddress()
	if err != nil {
		return "", nil, err
	}
	environment, err := remoteMCPProxyEnvironment(address, server, secrets)
	if err != nil {
		return "", nil, err
	}
	newCommand := e.newMCPProxyCommand
	if newCommand == nil {
		newCommand = defaultMCPProxyCommand
	}
	command := newCommand(ctx)
	processgroup.ConfigureCancellation(command)
	command.Env = environment
	if err := command.Start(); err != nil {
		return "", nil, fmt.Errorf("start Remote MCP proxy %s: %w", server.ID, err)
	}
	exited := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(exited)
	}()
	if err := waitForMCPProxyReady(address, server.ID, exited); err != nil {
		return "", exited, err
	}
	return address, exited, nil
}

func reserveLoopbackAddress() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	address := listener.Addr().String()
	_ = listener.Close()
	return address, nil
}

func waitForMCPProxyReady(address, serverID string, exited <-chan struct{}) error {
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		connection, dialErr := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if dialErr == nil {
			_ = connection.Close()
			return nil
		}
		probeTimer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-exited:
			probeTimer.Stop()
			return fmt.Errorf("remote MCP proxy %s exited before ready", serverID)
		case <-deadline.C:
			probeTimer.Stop()
			return fmt.Errorf("remote MCP proxy %s did not become ready", serverID)
		case <-probeTimer.C:
		}
	}
}

// remoteMCPProxyEnvironment 组装代理的启动环境。Gateway 绑定没有出口代理，
// 必须显式给出可信来源，代理才能把上游校验为同一 Gateway 而不是普通远端。
func remoteMCPProxyEnvironment(address string, server runnerv1.RemoteMCPLock, secrets map[string]string) ([]string, error) {
	headerJSON, _ := json.Marshal(server.CredentialHeaders)
	environment := []string{
		"FUSION_MCP_PROXY_LISTEN=" + address,
		"FUSION_MCP_PROXY_UPSTREAM=" + server.URL,
		"FUSION_MCP_PROXY_HEALTH_PATH=" + server.HealthPath,
		"FUSION_MCP_PROXY_CREDENTIAL_HEADERS=" + string(headerJSON),
		"FUSION_MCP_PROXY_EGRESS_URL=" + server.EgressProxyURL,
		"FUSION_MCP_PROXY_EGRESS_TASK=" + server.EgressProxyTaskID,
		"FUSION_MCP_PROXY_EGRESS_TOKEN_ENV=" + server.EgressProxyTokenEnv,
	}
	for name, value := range secrets {
		environment = append(environment, name+"="+value)
	}
	if server.MCPGateway {
		origin, err := gatewayOrigin(server.URL)
		if err != nil {
			return nil, err
		}
		environment = append(environment, "FUSION_MCP_PROXY_GATEWAY_ORIGIN="+origin)
	}
	return environment, nil
}

func gatewayOrigin(endpoint string) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil {
		return "", fmt.Errorf("invalid Gateway binding %q", endpoint)
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}
