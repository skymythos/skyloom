package capabilityprovisioner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// ResolvedAsset 是调用方已按当前用户重新鉴权并验证摘要的精确资产。
// Headers 只在调用期间传递，绝不写入 CapabilityLock。
type ResolvedAsset struct {
	Kind, ID, Name, Version, Digest, URL string
	Headers                              map[string]string
	Required                             bool
	// MCPGateway 只能来自控制面完成交换的运行配置，不能从市场 Source 读取。
	Stdio      *sandbox.StdioMCPLock
	StdioEnv   map[string]string
	MCPGateway bool
}

// PrepareResolved 合并已解析的 Marketplace 资产，续签覆盖全部 Skill 的下载令牌。
// 调用方负责资产授权；本入口负责运行锁、地址策略和临时凭据投影。
func (p *Provisioner) PrepareResolved(taskID, workNodeID string, result Result, assets []ResolvedAsset) (Result, error) {
	if p == nil {
		return Result{}, ErrInvalidConfig
	}
	if taskID == "" || workNodeID == "" {
		return Result{}, ErrInvalidConfig
	}
	result.Lock.Version = sandbox.CapabilityLockVersion
	if result.MCPSecrets == nil {
		result.MCPSecrets = map[string]sandbox.SecretMaterial{}
	}
	profile := sandbox.StageCapabilityProfile{WorkNodeID: workNodeID}
	for _, asset := range assets {
		if err := p.appendResolvedAsset(taskID, asset, &result, &profile); err != nil {
			return Result{}, err
		}
	}
	mergeResolvedProfile(&result.Lock, profile)
	if err := sandbox.ValidateCapabilityLock(result.Lock); err != nil {
		return Result{}, err
	}
	digests := resolvedSkillDigests(result.Lock)
	if len(digests) > 0 {
		token, expires, err := p.signDownloadToken(taskID, digests)
		if err != nil {
			return Result{}, err
		}
		result.DownloadToken, result.DownloadExpiresAt = token, expires
	}
	return result, nil
}

func (p *Provisioner) appendResolvedAsset(taskID string, asset ResolvedAsset, result *Result, profile *sandbox.StageCapabilityProfile) error {
	digest, err := hex.DecodeString(asset.Digest)
	if err != nil || len(digest) != sha256.Size || asset.Digest != strings.ToLower(asset.Digest) {
		return ErrCapabilityDigest
	}
	switch asset.Kind {
	case "skill":
		result.Lock.Skills = append(result.Lock.Skills, sandbox.SkillBundleLock{ID: asset.ID, SkillName: asset.Name, Version: asset.Version, Digest: "sha256:" + asset.Digest, BlobRef: asset.Digest, DownloadURL: p.downloadURL(asset.Digest), EntryPoint: "SKILL.md", Required: asset.Required})
		profile.Skills = append(profile.Skills, asset.ID)
	case "mcp":
		if asset.Stdio != nil {
			return appendResolvedStdio(asset, result, profile)
		}
		remote, secrets, err := p.resolvedRemoteMCP(taskID, asset, len(result.Lock.RemoteMCP))
		if err != nil {
			return err
		}
		result.Lock.RemoteMCP = append(result.Lock.RemoteMCP, remote)
		result.MCPSecrets[asset.ID] = secrets
		profile.MCP = append(profile.MCP, asset.ID)
	default:
		return ErrInvalidConfig
	}
	return nil
}

func (p *Provisioner) resolvedRemoteMCP(taskID string, asset ResolvedAsset, index int) (sandbox.RemoteMCPLock, sandbox.SecretMaterial, error) {
	if asset.MCPGateway {
		return p.resolvedGatewayMCP(asset, index)
	}
	upstream, err := p.mcpPolicy.Check(asset.URL)
	if err != nil {
		return sandbox.RemoteMCPLock{}, nil, err
	}
	endpoint := upstream.EscapedPath()
	if endpoint == "" || endpoint == "/" {
		endpoint = "/mcp"
	}
	sum := sha256.Sum256([]byte(asset.ID))
	remote := sandbox.RemoteMCPLock{ID: asset.ID, ServerName: "asset-" + hex.EncodeToString(sum[:8]), Version: asset.Version, URL: asset.URL, Transport: "streamable-http", ProxyPort: remoteMCPPortBase + index, EndpointPath: endpoint, HealthPath: endpoint, Required: asset.Required, CredentialHeaders: map[string]string{}, EgressProxyURL: p.egressProxy.String(), EgressProxyTaskID: taskID, EgressProxyTokenEnv: resolvedEgressEnvironment}
	secrets := sandbox.SecretMaterial{}
	for name, value := range asset.Headers {
		canonical := http.CanonicalHeaderKey(name)
		if canonical == "" || strings.ContainsAny(name+value, "\r\n") {
			return sandbox.RemoteMCPLock{}, nil, ErrInvalidMCP
		}
		if _, exists := remote.CredentialHeaders[canonical]; exists {
			return sandbox.RemoteMCPLock{}, nil, ErrInvalidMCP
		}
		key := sha256.Sum256([]byte(asset.ID + "\x00" + canonical))
		env := fmt.Sprintf("FUSION_ARTIFACT_MCP_%X", key[:8])
		remote.CredentialHeaders[canonical], secrets[env] = env, []byte(value)
	}
	return remote, secrets, nil
}

func mergeResolvedProfile(lock *sandbox.CapabilityLock, profile sandbox.StageCapabilityProfile) {
	for i := range lock.StageProfiles {
		if lock.StageProfiles[i].WorkNodeID == profile.WorkNodeID {
			lock.StageProfiles[i].Skills = append(lock.StageProfiles[i].Skills, profile.Skills...)
			lock.StageProfiles[i].MCP = append(lock.StageProfiles[i].MCP, profile.MCP...)
			return
		}
	}
	lock.StageProfiles = append(lock.StageProfiles, profile)
}

const resolvedEgressEnvironment = "FUSION_MCP_EGRESS_TOKEN"

func resolvedSkillDigests(lock sandbox.CapabilityLock) []string {
	digests := make([]string, 0, len(lock.Skills))
	for _, skill := range lock.Skills {
		digests = append(digests, strings.TrimPrefix(skill.Digest, "sha256:"))
	}
	return digests
}
