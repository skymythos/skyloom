package v1alpha1

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	CapabilitySupported      = "supported"
	CapabilityUnsupported    = "unsupported"
	CapabilityUnknown        = "unknown"
	ExecutionTargetMachine   = "machine"
	ExecutionTargetSandbox   = "sandbox"
	CapabilityPlanningMaxAge = 5 * time.Minute
)

// ExecutionCapabilitySnapshot 是执行端已授权的单个 CLI profile 能力快照。
// ObservedAt 表示探测时间，不进入 Revision；凭据、路径和任意命令不能进入此合同。
type ExecutionCapabilitySnapshot struct {
	TargetKind      string                       `json:"targetKind" yaml:"targetKind"`
	TargetID        string                       `json:"targetId" yaml:"targetId"`
	Revision        string                       `json:"revision" yaml:"revision"`
	ObservedAt      time.Time                    `json:"observedAt" yaml:"observedAt"`
	ManifestVersion string                       `json:"manifestVersion" yaml:"manifestVersion"`
	Platform        string                       `json:"platform" yaml:"platform"`
	Evidence        string                       `json:"evidence" yaml:"evidence"`
	Profile         ExecutionProfileCapabilities `json:"profile" yaml:"profile"`
	Features        ExecutionFeatures            `json:"features" yaml:"features"`
}

// ExecutionProfileCapabilities 冻结选定配置和运行时身份；本机执行必须携带两个可执行文件摘要。
type ExecutionProfileCapabilities struct {
	SupportedRuntimeIDs     []string `json:"supportedRuntimeIds,omitempty" yaml:"supportedRuntimeIds,omitempty"`
	ID                      string   `json:"id" yaml:"id"`
	Revision                string   `json:"revision" yaml:"revision"`
	RuntimeID               string   `json:"runtimeId" yaml:"runtimeId"`
	ModelID                 string   `json:"modelId,omitempty" yaml:"modelId,omitempty"`
	ModelSource             string   `json:"modelSource" yaml:"modelSource"`
	CLIExecutableSHA256     string   `json:"cliExecutableSha256,omitempty" yaml:"cliExecutableSha256,omitempty"`
	AdapterExecutableSHA256 string   `json:"adapterExecutableSha256,omitempty" yaml:"adapterExecutableSha256,omitempty"`
	Unattended              bool     `json:"unattended" yaml:"unattended"`
}

// ExecutionFeatures 对 unknown 一律按不能规划处理，避免未探测被误当作可用。
type ExecutionFeatures struct {
	Skills            string `json:"skills" yaml:"skills"`
	MCP               string `json:"mcp" yaml:"mcp"`
	Subagents         string `json:"subagents" yaml:"subagents"`
	SystemEnvironment string `json:"systemEnvironment" yaml:"systemEnvironment"`
}

func (s *ExecutionCapabilitySnapshot) Clone() *ExecutionCapabilitySnapshot {
	if s == nil {
		return nil
	}
	copy := *s
	copy.Profile.SupportedRuntimeIDs = append([]string(nil), s.Profile.SupportedRuntimeIDs...)
	return &copy
}

// Seal 计算内容摘要；相同配置重新探测只更新时间，不改变能力版本。
func (s *ExecutionCapabilitySnapshot) Seal() {
	if s != nil {
		s.Revision = s.digest()
	}
}
func (s *ExecutionCapabilitySnapshot) digest() string {
	copy := *s
	copy.Revision = ""
	copy.ObservedAt = time.Time{}
	data, _ := json.Marshal(copy)
	hash := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(hash[:])
}

// Validate 验证冻结合同，不检查时效，因此历史任务可恢复；新规划须使用 ValidateForPlanning。
func (s *ExecutionCapabilitySnapshot) Validate() error {
	if s == nil {
		return errors.New("execution capabilities are required")
	}
	if s.TargetKind != ExecutionTargetMachine && s.TargetKind != ExecutionTargetSandbox {
		return errors.New("invalid execution capability target")
	}
	for _, v := range []string{s.TargetID, s.Platform, s.Evidence, s.Profile.ID, s.Profile.Revision, s.Profile.RuntimeID} {
		if strings.TrimSpace(v) == "" || len(v) > 256 || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("execution capability identity is incomplete")
		}
	}
	if s.ManifestVersion != APIVersion || s.ObservedAt.IsZero() {
		return errors.New("invalid execution capability manifest version or observation time")
	}
	if s.Profile.ModelSource != ModelSourceLocalCLI && s.Profile.ModelSource != ModelSourcePlatform {
		return errors.New("invalid execution capability model source")
	}
	if !s.Profile.Unattended {
		return errors.New("execution profile does not permit unattended workflows")
	}
	for _, v := range []string{s.Features.Skills, s.Features.MCP, s.Features.Subagents, s.Features.SystemEnvironment} {
		if v != CapabilitySupported && v != CapabilityUnsupported && v != CapabilityUnknown {
			return errors.New("invalid execution feature support state")
		}
	}
	if parts := strings.Split(s.Platform, "/"); len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return errors.New("invalid execution capability platform")
	}
	if s.Evidence != "observed" && s.Evidence != "declared" {
		return errors.New("invalid execution capability evidence")
	}
	if s.TargetKind == ExecutionTargetMachine && (s.Profile.ModelSource != ModelSourceLocalCLI || s.Evidence != "observed") {
		return errors.New("machine execution capabilities require an observed local CLI profile")
	}
	if s.Profile.ModelSource == ModelSourceLocalCLI && s.TargetKind != ExecutionTargetMachine {
		return errors.New("local CLI capabilities require a machine target")
	}
	for _, id := range s.Profile.SupportedRuntimeIDs {
		if id == "" || (s.Profile.ModelSource == ModelSourceLocalCLI && id != s.Profile.RuntimeID) {
			return errors.New("execution capability runtime list conflicts with selected profile")
		}
	}
	if s.Profile.ModelSource == ModelSourceLocalCLI {
		for _, v := range []string{s.Profile.CLIExecutableSHA256, s.Profile.AdapterExecutableSHA256} {
			raw, err := hex.DecodeString(strings.TrimPrefix(v, "sha256:"))
			if err != nil || len(raw) != sha256.Size {
				return errors.New("local execution capabilities require executable digests")
			}
		}
	}
	if s.Revision != s.digest() {
		return errors.New("execution capability revision mismatch")
	}
	return nil
}

// ValidateForPlanning 拒绝过期或未来探测；例如六分钟前的配置必须重新向执行端查询。
func (s *ExecutionCapabilitySnapshot) ValidateForPlanning(now time.Time) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if now.Sub(s.ObservedAt) > CapabilityPlanningMaxAge || s.ObservedAt.After(now.Add(time.Minute)) {
		return errors.New("execution capabilities are stale")
	}
	return nil
}

// ValidateStage 以冻结能力校验编译后的 WorkNode；不支持 MCP 的机器不能接受带 MCP 的 YAML。
func (s *ExecutionCapabilitySnapshot) ValidateStage(stage Stage) error {
	if err := s.Validate(); err != nil {
		return err
	}
	supportedRuntime := stage.Agent.Runtime.Name == s.Profile.RuntimeID
	for _, id := range s.Profile.SupportedRuntimeIDs {
		supportedRuntime = supportedRuntime || id == stage.Agent.Runtime.Name
	}
	if !supportedRuntime {
		return fmt.Errorf("worknode %s runtime does not match execution capabilities", stage.ID)
	}
	source := stage.Agent.Model.Source
	if source == "" {
		source = ModelSourcePlatform
	}
	if source != s.Profile.ModelSource || stage.Agent.Model.Profile != s.Profile.ID || stage.Agent.Model.Name != s.Profile.ModelID {
		return fmt.Errorf("worknode %s model profile does not match execution capabilities", stage.ID)
	}
	if source == ModelSourceLocalCLI {
		selection := stage.Agent.Model.LocalCLI
		if selection == nil || selection.MachineID != s.TargetID || selection.ProfileRevision != s.Profile.Revision {
			return errors.New("local CLI selection does not match execution capabilities")
		}
	}
	for _, need := range []struct {
		required      bool
		support, name string
	}{
		{len(stage.Skills) > 0, s.Features.Skills, "skills"},
		{len(stage.MCPServers) > 0, s.Features.MCP, "MCP"},
		{len(stage.Subagents) > 0 || stage.Agent.Runtime.Settings.SubagentsEnabled, s.Features.Subagents, "subagents"},
	} {
		if need.required && need.support != CapabilitySupported {
			return fmt.Errorf("worknode %s requires unsupported %s", stage.ID, need.name)
		}
	}
	for _, env := range stage.Environment {
		if env.ValueFromSystemEnv != "" && s.Features.SystemEnvironment != CapabilitySupported {
			return fmt.Errorf("worknode %s requires unsupported system environment", stage.ID)
		}
	}
	return nil
}
