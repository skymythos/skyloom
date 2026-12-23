package conversationworkspace

import (
	"context"
	"encoding/json"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// prepareLocalSessionTools 只在同一 Runtime 连接确认协议后签发本地工具许可。
// 旧端明确返回 invalid 时保留远端工具；通信或代次校验失败不能伪装成旧版本。
func (c *AgentConversationClient) prepareLocalSessionTools(ctx context.Context, principal iam.Principal, request *native.RunRequest, accepted api.Accept, call func(context.Context, api.Request) (api.Response, error)) (func(), error) {
	if c.LocalSessionTools == nil {
		return func() {}, nil
	}
	if c.Capabilities == nil {
		return nil, ErrUnavailable
	}
	version, err := selectLocalSessionToolsVersion(ctx, request, call)
	if err != nil || version == 0 {
		return func() {}, err
	}
	tools, closeTools, err := c.LocalSessionTools(ctx, principal, *request, accepted, version)
	if err != nil || closeTools == nil || !native.ValidSessionTools(&tools) || tools.Version != version {
		if closeTools != nil {
			closeTools()
		}
		return nil, ErrUnavailable
	}
	request.SessionTools = &tools
	return closeTools, nil
}

func selectLocalSessionToolsVersion(ctx context.Context, request *native.RunRequest, call func(context.Context, api.Request) (api.Response, error)) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	response, err := call(ctx, api.Request{Operation: api.OperationSessionToolsCapabilities, WorkspaceID: request.WorkspaceID})
	if err != nil {
		return 0, ErrUnavailable
	}
	if response.Error == "invalid" {
		return 0, nil
	}
	if response.Error != "" {
		return 0, ErrUnavailable
	}
	var capabilities api.SessionToolsCapabilities
	if json.Unmarshal(response.Data, &capabilities) != nil || capabilities.RuntimeGeneration != request.RuntimeGeneration || capabilities.Versions == nil || len(capabilities.Versions) > 16 {
		return 0, ErrUnavailable
	}
	return selectSupportedSessionVersion(capabilities.Versions)
}

func selectSupportedSessionVersion(versions []int) (int, error) {
	seen := make(map[int]bool, len(versions))
	selected := 0
	for _, version := range versions {
		if version <= 0 || seen[version] {
			return 0, ErrUnavailable
		}
		seen[version] = true
		if (version == native.SessionToolsVersion || version == native.SessionToolsProjectVersion || version == native.SessionToolsDispatchVersion || version == native.SessionToolsBrowserVersion) && version > selected {
			selected = version
		}
	}
	return selected, nil
}
