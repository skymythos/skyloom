package acpdriver

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/smartapproval"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	acp "github.com/coder/acp-go-sdk"
	"github.com/google/uuid"
)

func (d *Driver) composerPermission(ctx context.Context, request dagrun.StageRequest, input acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	selection := request.Model.Composer
	if selection == nil || selection.ActionMode == "" {
		return automaticPermission(input), nil
	}
	read := nativeReadOperation(input)
	if selection.WorkMode == "plan" && !read {
		return deniedPermission(), nil
	}
	if selection.ActionMode == "automatic" {
		return automaticPermission(input), nil
	}
	title := permissionTitle(input, d.config.Model.Secret)
	if selection.ActionMode == "confirm_each" && read {
		return automaticPermission(input), nil
	}
	if selection.ActionMode == "smart_approval" {
		decision := d.decideComposerSmartApproval(ctx, request, input, title)
		if decision.Outcome == smartapproval.OutcomeAllow {
			return automaticPermission(input), nil
		}
		if decision.Reason != "" {
			title = title + "（" + decision.Reason + "）"
		}
	}
	if request.AskQuestion == nil {
		return deniedPermission(), nil
	}
	schema := nativePermissionSchema(input.Options)
	if schema == nil {
		return deniedPermission(), nil
	}
	question, err := request.AskQuestion(ctx, "native-permission-"+uuid.NewString(), "Agent 请求审批："+title, schema)
	if err != nil {
		return deniedPermission(), err
	}
	return permissionAnswer(input.Options, question), nil
}

func (d *Driver) decideComposerSmartApproval(ctx context.Context, request dagrun.StageRequest, input acp.RequestPermissionRequest, title string) smartapproval.Decision {
	resolved := d.workNodeModel(request.Stage.ID)
	kind := ""
	if input.ToolCall.Kind != nil {
		kind = string(*input.ToolCall.Kind)
	}
	protocol := request.Model.Protocol
	if protocol == "" {
		protocol = resolved.Protocol
	}
	modelID := request.Model.ModelID
	if modelID == "" {
		modelID = resolved.ModelID
	}
	providerID := request.Model.ProviderID
	if providerID == "" {
		providerID = resolved.ProviderID
	}
	return d.reviewer.Decide(ctx, smartapproval.Request{
		WorkDir:    request.WorkDir,
		UserPrompt: request.ComposerUserText,
		ToolTitle:  title,
		ToolKind:   kind,
		ToolInput:  composerPermissionInput(input, resolved.Secret, d.config.Model.Secret),
		Model: smartapproval.Model{
			Protocol:   protocol,
			BaseURL:    resolved.BaseURL,
			APIKey:     resolved.Secret,
			ModelID:    modelID,
			ProviderID: providerID,
		},
	})
}

func composerPermissionInput(input acp.RequestPermissionRequest, secrets ...string) string {
	var raw []byte
	switch {
	case input.ToolCall.RawInput != nil:
		raw, _ = json.Marshal(input.ToolCall.RawInput)
	case input.Meta["codex"] != nil:
		raw, _ = json.Marshal(input.Meta["codex"])
	case len(input.ToolCall.Locations) > 0:
		for _, loc := range input.ToolCall.Locations {
			if strings.TrimSpace(loc.Path) != "" {
				raw, _ = json.Marshal(map[string]any{"path": loc.Path})
				break
			}
		}
	}
	text := string(raw)
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	if len(text) <= 8192 {
		return text
	}
	end := 8192
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}
func nativeReadOperation(input acp.RequestPermissionRequest) bool {
	return input.ToolCall.Kind != nil && (*input.ToolCall.Kind == acp.ToolKindRead || *input.ToolCall.Kind == acp.ToolKindSearch)
}
func oncePermission(option acp.PermissionOption) bool {
	return option.Kind == acp.PermissionOptionKindAllowOnce || option.Kind == acp.PermissionOptionKindRejectOnce
}
func nativePermissionSchema(options []acp.PermissionOption) json.RawMessage {
	values := []string{}
	names := []string{}
	for _, option := range options {
		if oncePermission(option) {
			values = append(values, string(option.OptionId))
			names = append(names, option.Name)
		}
	}
	if len(values) == 0 || len(values) > 16 {
		return nil
	}
	body, _ := json.Marshal(map[string]any{"type": "object", "required": []string{"decision"}, "properties": map[string]any{"decision": map[string]any{"type": "string", "title": "审批决定", "enum": values, "description": strings.Join(names, " / ")}}, "additionalProperties": false})
	return body
}
func permissionTitle(input acp.RequestPermissionRequest, secret string) string {
	title := "原生工具操作"
	if input.ToolCall.Title != nil && strings.TrimSpace(*input.ToolCall.Title) != "" {
		title = strings.TrimSpace(*input.ToolCall.Title)
	}
	if isGenericComposerTitle(title) {
		if summary := composerTargetSummary(composerPermissionInput(input, secret)); summary != "" {
			title = title + ": " + summary
		}
	}
	if secret != "" {
		title = strings.ReplaceAll(title, secret, "[REDACTED]")
	}
	if len(title) > 512 {
		title = title[:512]
		for !utf8.ValidString(title) {
			title = title[:len(title)-1]
		}
	}
	return title
}

var genericComposerTitles = map[string]struct{}{
	"原生工具操作": {}, "permission required": {}, "bash": {}, "sh": {}, "zsh": {}, "pwsh": {}, "powershell": {}, "shell": {},
	"terminal": {}, "exec": {}, "exec_command": {}, "command": {}, "run_command": {}, "run_shell_command": {},
	"run command": {}, "run command?": {}, "run command with file reads": {},
	"write": {}, "write_file": {}, "edit": {}, "edit_file": {}, "apply_patch": {},
	"editing files": {}, "edit files": {}, "make edits": {}, "make edits?": {},
	"read": {}, "read_file": {}, "read file": {}, "list files": {}, "search files": {},
	"grep": {}, "rg": {}, "ripgrep": {}, "find": {}, "ls": {}, "glob": {},
	"run_code": {}, "use tool?": {}, "grant permissions?": {}, "additional sandbox permissions": {}, "allow network access?": {},
}

func isGenericComposerTitle(title string) bool {
	_, ok := genericComposerTitles[strings.ToLower(strings.TrimSpace(title))]
	return ok
}

func composerTargetSummary(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(trimmed), &parsed) != nil {
		return normalizeComposerSummary(trimmed)
	}
	for _, key := range []string{"command", "cmd", "script", "code"} {
		if text := composerCommandText(parsed[key]); text != "" {
			return normalizeComposerSummary(text)
		}
	}
	for _, key := range []string{"path", "file_path", "filePath", "target_file", "url", "host"} {
		if s, ok := parsed[key].(string); ok && strings.TrimSpace(s) != "" {
			return normalizeComposerSummary(s)
		}
	}
	return ""
}

func composerCommandText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

func normalizeComposerSummary(raw string) string {
	joined := strings.Join(strings.Fields(raw), " ")
	runes := []rune(joined)
	if len(runes) > 160 {
		return strings.TrimSpace(string(runes[:160])) + "…"
	}
	return joined
}
func permissionAnswer(options []acp.PermissionOption, question uq.Question) acp.RequestPermissionResponse {
	if question.State != uq.StateAnswered {
		return deniedPermission()
	}
	var answer struct {
		Decision string `json:"decision"`
	}
	if json.Unmarshal(question.Answers, &answer) != nil {
		return deniedPermission()
	}
	for _, option := range options {
		if string(option.OptionId) == answer.Decision && oncePermission(option) {
			return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(option.OptionId)}
		}
	}
	return deniedPermission()
}
func deniedPermission() acp.RequestPermissionResponse {
	return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}
}
func automaticPermission(input acp.RequestPermissionRequest) acp.RequestPermissionResponse {
	for _, option := range input.Options {
		if option.Kind == acp.PermissionOptionKindAllowOnce {
			return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(option.OptionId)}
		}
	}
	return deniedPermission()
}
