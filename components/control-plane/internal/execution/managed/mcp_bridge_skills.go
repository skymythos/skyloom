package managed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

// SkillCatalog 为托管运行时的 Streamable HTTP MCP 桥提供只读 Skill 清单与内容读取能力（SEP-2640）。
type SkillCatalog interface {
	ListSkills(ctx context.Context, workspaceID string) ([]mcpskills.SkillManifest, error)
	ReadSkillResource(ctx context.Context, workspaceID string, parsed mcpskills.ParsedURI) (content []byte, expectedSHA256 string, mediaType string, err error)
}

type mcpServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type mcpInitializeResult struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    mcpCapabilities `json:"capabilities"`
	ServerInfo      mcpServerInfo   `json:"serverInfo"`
}

type mcpToolSchemaProperty struct {
	Type string `json:"type"`
}

type mcpToolInputSchema struct {
	Type       string                           `json:"type"`
	Properties map[string]mcpToolSchemaProperty `json:"properties"`
	Required   []string                         `json:"required"`
}

type mcpToolDefinition struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	InputSchema mcpToolInputSchema `json:"inputSchema"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolCallResult struct {
	Content []mcpTextContent `json:"content"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type mcpRPCErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpRPCErrorResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   mcpRPCErrorBody `json:"error"`
}

type mcpSkillsExtensionCap struct {
	AllowScripts bool `json:"allowScripts"`
}

type mcpCapabilities struct {
	Tools      struct{}                         `json:"tools"`
	Resources  *struct{}                        `json:"resources,omitempty"`
	Extensions map[string]mcpSkillsExtensionCap `json:"extensions,omitempty"`
}

func (b *MCPBridge) initializeCapabilities() mcpCapabilities {
	caps := mcpCapabilities{}
	if b.skillsCatalog != nil && mcpskills.AdvertiseExtension(mcpskills.TransportStreamableHTTP, b.skillsPolicy) {
		resCap := struct{}{}
		caps.Resources = &resCap
		caps.Extensions = map[string]mcpSkillsExtensionCap{
			mcpskills.ExtensionID: {AllowScripts: b.skillsPolicy.AllowScripts},
		}
	}
	return caps
}

func (b *MCPBridge) handleSkillsList(w http.ResponseWriter, ctx context.Context, lease *mcpLease, id json.RawMessage) {
	if b.skillsCatalog == nil || !mcpskills.AdvertiseExtension(mcpskills.TransportStreamableHTTP, b.skillsPolicy) {
		writeMCPRPCError(w, id, -32601, "skills extension not enabled")
		return
	}
	manifests, err := b.skillsCatalog.ListSkills(ctx, lease.workspaceID)
	if err != nil {
		writeMCPRPCError(w, id, -32603, "failed to list skills")
		return
	}
	filtered := make([]mcpskills.SkillManifest, 0, len(manifests))
	for _, m := range manifests {
		if mcpskills.ValidateManifest(m) != nil {
			continue
		}
		filtered = append(filtered, filterManifestResources(m, b.skillsPolicy))
	}
	writeMCPRPCResult(w, id, struct {
		Skills []mcpskills.SkillManifest `json:"skills"`
	}{Skills: filtered})
}

func (b *MCPBridge) handleSkillsGet(w http.ResponseWriter, ctx context.Context, lease *mcpLease, req mcpRPCRequest) {
	if b.skillsCatalog == nil || !mcpskills.AdvertiseExtension(mcpskills.TransportStreamableHTTP, b.skillsPolicy) {
		writeMCPRPCError(w, req.ID, -32601, "skills extension not enabled")
		return
	}
	var params struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		writeMCPRPCError(w, req.ID, -32602, "skill name is required")
		return
	}
	manifests, err := b.skillsCatalog.ListSkills(ctx, lease.workspaceID)
	if err != nil {
		writeMCPRPCError(w, req.ID, -32603, "failed to query skills")
		return
	}
	for _, m := range manifests {
		if m.Name == strings.TrimSpace(params.Name) && mcpskills.ValidateManifest(m) == nil {
			writeMCPRPCResult(w, req.ID, struct {
				Skill mcpskills.SkillManifest `json:"skill"`
			}{Skill: filterManifestResources(m, b.skillsPolicy)})
			return
		}
	}
	writeMCPRPCError(w, req.ID, -32602, "skill not found")
}

func (b *MCPBridge) handleSkillResourceRead(w http.ResponseWriter, ctx context.Context, lease *mcpLease, req mcpRPCRequest) {
	if b.skillsCatalog == nil {
		writeMCPRPCError(w, req.ID, -32601, "resources not enabled")
		return
	}
	uri, ok := decodeResourceReadURI(req.Params)
	if !ok {
		writeMCPRPCError(w, req.ID, -32602, "resource uri is required")
		return
	}
	parsed, err := mcpskills.AuthorizeResource(b.skillsPolicy, uri)
	if err != nil {
		writeSkillResourceError(w, req.ID, err)
		return
	}
	content, expectedSHA, mediaType, err := b.skillsCatalog.ReadSkillResource(ctx, lease.workspaceID, parsed)
	if err != nil {
		writeMCPRPCError(w, req.ID, -32603, "failed to read skill resource")
		return
	}
	if err := mcpskills.VerifyContentDigest(expectedSHA, content); err != nil {
		writeMCPRPCError(w, req.ID, -32603, "skill resource digest verification failed")
		return
	}
	writeMCPRPCResult(w, req.ID, struct {
		Contents []mcpSkillResourceEntry `json:"contents"`
	}{Contents: []mcpSkillResourceEntry{buildSkillResourceEntry(uri, mediaType, content)}})
}

type mcpSkillResourceEntry struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

func decodeResourceReadURI(raw json.RawMessage) (string, bool) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return "", false
	}
	uri := strings.TrimSpace(params.URI)
	return uri, uri != ""
}

func buildSkillResourceEntry(uri, mediaType string, content []byte) mcpSkillResourceEntry {
	if mediaType == "" {
		mediaType = "text/plain; charset=utf-8"
	}
	entry := mcpSkillResourceEntry{URI: uri, MimeType: mediaType}
	if strings.HasPrefix(mediaType, "text/") || strings.Contains(mediaType, "json") || strings.Contains(mediaType, "markdown") {
		entry.Text = string(content)
		return entry
	}
	entry.Blob = base64.StdEncoding.EncodeToString(content)
	return entry
}

func filterManifestResources(m mcpskills.SkillManifest, policy mcpskills.Policy) mcpskills.SkillManifest {
	if policy.AllowScripts {
		return m
	}
	allowed := make([]mcpskills.ResourceDescriptor, 0, len(m.Resources))
	for _, r := range m.Resources {
		parsed, err := mcpskills.ParseSkillURI(r.URI)
		if err == nil && !mcpskills.IsScriptPath(parsed.Segments) {
			allowed = append(allowed, r)
		}
	}
	m.Resources = allowed
	return m
}

func writeSkillResourceError(w http.ResponseWriter, id json.RawMessage, err error) {
	switch {
	case errors.Is(err, mcpskills.ErrSkillsDisabled):
		writeMCPRPCError(w, id, -32601, "skills extension disabled")
	case errors.Is(err, mcpskills.ErrScriptBlocked):
		writeMCPRPCError(w, id, -32003, "script resource blocked by policy")
	default:
		writeMCPRPCError(w, id, -32602, "invalid skill resource URI")
	}
}
