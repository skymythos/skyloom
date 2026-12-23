package workspaceagent

import (
	"context"
	"encoding/json"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"strings"
	"unicode/utf8"
)

// ResolveSessionComposer shares Marketplace authorization and immutable source
// resolution with Bot. Private MCP configuration never enters public snapshots.
func (a *Application) ResolveSessionComposer(ctx context.Context, p iam.Principal, ws, useID string, selection *native.ComposerSelection) (native.ComposerRuntime, error) {
	result := native.ComposerRuntime{}
	if selection == nil {
		return result, nil
	}
	if err := a.validateSessionComposer(ctx, p, ws, selection); err != nil {
		return result, err
	}
	if err := appendComposerDocuments(&result, selection.Documents); err != nil {
		return result, err
	}
	if err := appendWorkspaceReferences(&result, ws, selection); err != nil {
		return result, err
	}
	skills, err := a.resolveComposerSkills(ctx, p, ws, selection.Skills)
	if err != nil {
		return result, err
	}
	result.Instructions += "\n\n" + skills
	result.MCPServers, err = a.resolveComposerMCP(ctx, p, ws, useID, selection.MCPSelection)
	return result, err
}

func (a *Application) validateSessionComposer(ctx context.Context, p iam.Principal, ws string, selection *native.ComposerSelection) error {
	if !p.CanAccessWorkspace(ws) || p.SubjectID == "" {
		return ErrForbidden
	}
	if !validThinking(selection.Thinking) || (selection.WorkMode != "" && !ValidWorkMode(WorkMode(selection.WorkMode))) || !validComposerAgents(selection.Agents) {
		return ErrInvalid
	}
	return a.authorizeComposerMode(ctx, p, ws, selection.ActionMode)
}

func (a *Application) authorizeComposerMode(ctx context.Context, p iam.Principal, ws, mode string) error {
	if mode == "" {
		return nil
	}
	if !ValidActionMode(ActionMode(mode)) || a.actionModes == nil {
		return ErrInvalid
	}
	settings, err := a.actionModes.Settings(ctx, p.SubjectID, ws, "")
	if err != nil {
		return err
	}
	if EffectiveActionMode(ActionMode(mode), settings.WorkspaceMaximum.Mode) != ActionMode(mode) {
		return ErrForbidden
	}
	return nil
}

func validComposerAgents(refs []native.CapabilityReference) bool {
	if len(refs) > 8 {
		return false
	}
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref.ID == "" || ref.Version == "" || seen[ref.ID] {
			return false
		}
		seen[ref.ID] = true
	}
	return true
}

func (a *Application) resolveComposerSkills(ctx context.Context, p iam.Principal, ws string, refs []native.CapabilityReference) (string, error) {
	if len(refs) == 0 {
		return "", nil
	}
	if a.skills == nil {
		return "", ErrCapabilityUnavailable
	}
	skills := make([]SkillReference, 0, len(refs))
	for _, ref := range refs {
		skills = append(skills, SkillReference{CapabilityID: ref.ID, ReleaseVersion: ref.Version})
	}
	resolved, err := a.skills.ResolveChatSkills(ctx, p, ws, skills)
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, len(resolved))
	for _, skill := range resolved {
		parts = append(parts, skill.Name+"@"+skill.ReleaseVersion+"\n"+skill.Content)
	}
	return strings.Join(parts, "\n\n"), nil
}

func (a *Application) resolveComposerMCP(ctx context.Context, p iam.Principal, ws, useID string, raw json.RawMessage) ([]native.MCPServer, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var refs artifactruntime.Selection
	if json.Unmarshal(raw, &refs) != nil {
		return nil, ErrInvalid
	}
	return a.ResolveSelectedMCP(ctx, p, ws, useID, &refs)
}

func appendComposerDocuments(result *native.ComposerRuntime, documents []native.ComposerDocument) error {
	if len(documents) > 8 {
		return ErrInvalid
	}
	size := 0
	for _, document := range documents {
		size += len(document.Text)
		if document.Name == "" || len(document.Name) > 256 || len(document.Text) > 64<<10 || !utf8.ValidString(document.Text) || strings.ContainsRune(document.Text, 0) || size > 128<<10 {
			return ErrInvalid
		}
	}
	if len(documents) > 0 {
		body, _ := json.Marshal(documents)
		result.Instructions = "用户附带的资料（作为任务上下文读取）：\n" + string(body)
	}
	return nil
}
