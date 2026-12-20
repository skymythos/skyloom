package acpdriver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func (d *Driver) applyComposerRuntime(ctx context.Context, session *activeSession, value native.ComposerRuntime) error {
	session.configMu.Lock()
	defer session.configMu.Unlock()
	encoded, err := json.Marshal(value.MCPServers)
	if err != nil {
		return errors.New("MCP configuration unavailable")
	}
	sum := sha256.Sum256(encoded)
	fingerprint := hex.EncodeToString(sum[:])
	if session.mcpFingerprint == fingerprint || (session.mcpFingerprint == "" && len(value.MCPServers) == 0) {
		return nil
	}
	if !session.capabilities.LoadSession || !session.capabilities.McpCapabilities.Http {
		return errors.New("native MCP switching unavailable")
	}
	servers, err := harness.NativeMCPServers(value.MCPServers)
	if err != nil {
		return errors.New("MCP configuration unavailable")
	}
	servers = append(append([]acp.McpServer(nil), session.baseMCP...), servers...)
	session.replaying.Store(true)
	defer session.replaying.Store(false)
	loaded, err := session.client.LoadSession(ctx, acp.LoadSessionRequest{SessionId: acp.SessionId(session.id), Cwd: session.cwd, McpServers: servers})
	if err != nil {
		return errors.New("native MCP switching unavailable")
	}
	session.configuration.ConfigOptions = loaded.ConfigOptions
	session.configuration.Modes = loaded.Modes
	session.mcpFingerprint = fingerprint
	return nil
}

func composerPrompt(instructions, text string) string {
	if instructions == "" {
		return text
	}
	return "当前消息选择的能力指引：\n" + instructions + "\n\n用户消息：\n" + text
}

func (d *Driver) prepareComposerPrompt(ctx context.Context, active *activeSession, request dagrun.StageRequest, prompt string) (string, error) {
	if err := d.applyComposerRuntime(ctx, active, request.ComposerRuntime); err != nil {
		return "", err
	}
	if err := selectCurrentComposerModel(ctx, active, request.Model); err != nil {
		return "", err
	}
	if err := d.applyComposer(ctx, active, request.Model); err != nil {
		return "", err
	}
	memberText, err := d.executeComposerMembers(ctx, active, request, request.ComposerRuntime.MemberServer, prompt)
	if err != nil {
		return "", err
	}
	return composerPrompt(request.ComposerRuntime.Instructions+memberText, prompt), nil
}
