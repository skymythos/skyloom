package v1alpha1

import (
	"errors"
	"strings"
)

const (
	ModelSourcePlatform = "platform"
	ModelSourceLocalCLI = "local_cli"
)

// LocalCLISelection 冻结机器上的项目授权与 CLI 配置，不承载平台网关或凭据。
// ProfileRevision 来自机器的项目与 CLI 配置指纹；执行时必须核对仍然匹配。
// ModelID 为空表示明确继承该 CLI 的默认模型，不能替换为平台模型。
type LocalCLISelection struct {
	MachineID       string `yaml:"machineId" json:"machineId"`
	ProjectID       string `yaml:"projectId,omitempty" json:"projectId,omitempty"`
	ProfileID       string `yaml:"profileId" json:"profileId"`
	ProfileRevision string `yaml:"profileRevision" json:"profileRevision"`
	RuntimeID       string `yaml:"runtimeId" json:"runtimeId"`
	ModelID         string `yaml:"modelId,omitempty" json:"modelId,omitempty"`
}

// Validate 检查冻结选择的完整性，不证明机器当前在线或用户仍获授权。
// 完整的 codex/claude/pi 配置可通过；缺失版本或携带换行的标识会被拒绝。
func (s *LocalCLISelection) Validate() error {
	if s == nil {
		return errors.New("local CLI selection is required")
	}
	for _, value := range []string{s.MachineID, s.ProfileID, s.ProfileRevision} {
		if strings.TrimSpace(value) == "" || len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") {
			return errors.New("local CLI selection identity is incomplete")
		}
	}
	if len(s.ProjectID) > 256 || strings.ContainsAny(s.ProjectID, "\r\n\x00") {
		return errors.New("invalid local CLI project")
	}
	if s.RuntimeID != "codex" && s.RuntimeID != "claude" && s.RuntimeID != "pi" {
		return errors.New("unsupported local CLI runtime")
	}
	if len(s.ModelID) > 200 || strings.ContainsAny(s.ModelID, "\r\n\x00") {
		return errors.New("invalid local CLI model")
	}
	return nil
}

func validateModel(model Model) error {
	switch model.Source {
	case ModelSourceLocalCLI:
		if err := model.LocalCLI.Validate(); err != nil {
			return err
		}
		if model.Gateway != (ModelGateway{}) || model.Protocol != "" {
			return errors.New("local CLI model cannot declare a platform gateway or protocol")
		}
		if model.Name != model.LocalCLI.ModelID || model.Profile != model.LocalCLI.ProfileID {
			return errors.New("local CLI model must match its frozen selection")
		}
		return nil
	case "", ModelSourcePlatform:
		if model.LocalCLI != nil {
			return errors.New("platform model cannot declare a local CLI selection")
		}
		if strings.TrimSpace(model.Provider) == "" || strings.TrimSpace(model.Name) == "" || strings.TrimSpace(model.Profile) == "" || model.Gateway.ID == "" || model.Gateway.Revision == 0 || model.Gateway.CredentialRevision == 0 || model.Gateway.Address == "" || !environmentPattern.MatchString(model.Gateway.APIKeyFromSystemEnv) {
			return errors.New("stage requires one exact model and gateway system environment reference")
		}
		if protocol := strings.TrimSpace(model.Protocol); protocol != "" && protocol != "openai-responses" && protocol != "anthropic-messages" && protocol != "openai-chat-completions" {
			return errors.New("stage model protocol is invalid")
		}
		return nil
	default:
		return errors.New("unsupported model source")
	}
}
