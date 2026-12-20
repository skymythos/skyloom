package acpbot

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

func extractPermissionReason(meta map[string]any) string {
	if len(meta) == 0 {
		return ""
	}
	var candidates []string
	if fp, ok := meta["fusion/permission"].(map[string]any); ok {
		candidates = append(candidates, stringValue(fp["reason"]))
	}
	if air, ok := nestedMap(meta, "jetbrains", "air", "permission"); ok {
		candidates = append(candidates, stringValue(air["description"]))
	}
	if prompt, ok := meta["permission_prompt"].(map[string]any); ok {
		candidates = append(candidates, stringValue(prompt["description"]))
	}
	for _, candidate := range candidates {
		cleaned := cleanSingleLineText(stripReasonPrefix(candidate), maxPermissionReasonRunes)
		if cleaned != "" {
			return cleaned
		}
	}
	return ""
}

func extractInputReason(rawInput string) string {
	var m map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(rawInput)), &m) != nil {
		return ""
	}
	for _, key := range []string{"justification", "description", "command_description"} {
		if cleaned := cleanSingleLineText(stripReasonPrefix(stringValue(m[key])), maxPermissionReasonRunes); cleaned != "" {
			return cleaned
		}
	}
	return ""
}

func extractProtocolPermissionTitle(meta map[string]any) string {
	if len(meta) == 0 {
		return ""
	}
	var candidates []string
	if air, ok := nestedMap(meta, "jetbrains", "air", "permission"); ok {
		candidates = append(candidates, stringValue(air["title"]))
	}
	if prompt, ok := meta["permission_prompt"].(map[string]any); ok {
		candidates = append(candidates, stringValue(prompt["title"]))
	}
	for _, candidate := range candidates {
		cleaned := cleanSingleLineText(candidate, maxPermissionTargetRunes)
		if cleaned != "" && !isGenericPermissionTitle(cleaned) {
			return cleaned
		}
	}
	return ""
}

func formatPermissionTitle(rawTitle string, meta map[string]any, kind, targetSummary, reason string) string {
	isPlaceholder := rawTitle == "" || strings.EqualFold(rawTitle, "Permission required")
	if !isPlaceholder && !isGenericPermissionTitle(rawTitle) {
		return rawTitle
	}
	base := rawTitle
	if isPlaceholder {
		if protoTitle := extractProtocolPermissionTitle(meta); protoTitle != "" {
			base = protoTitle
		} else {
			base = permissionActionLabel(kind, targetSummary)
		}
	}
	if targetSummary != "" {
		return base + ": " + targetSummary
	}
	if reason != "" {
		return fmt.Sprintf("%s（%s）", base, reason)
	}
	return base
}

func permissionActionLabel(kind, targetSummary string) string {
	switch kind {
	case "execute":
		return "执行命令"
	case "edit":
		return "修改文件"
	case "read":
		return "读取文件"
	case "search":
		return "搜索内容"
	case "switch_mode":
		return "切换工作模式"
	}
	if targetSummary != "" {
		return "执行操作"
	}
	return "工具操作确认"
}

var genericPermissionTitles = map[string]struct{}{
	"permission required": {}, "bash": {}, "sh": {}, "zsh": {}, "pwsh": {}, "powershell": {}, "shell": {}, "terminal": {},
	"exec": {}, "exec_command": {}, "command": {}, "run_command": {}, "run_shell_command": {},
	"run command": {}, "run command?": {}, "run command with file reads": {},
	"write": {}, "write_file": {}, "edit": {}, "edit_file": {}, "apply_patch": {},
	"editing files": {}, "edit files": {}, "make edits": {}, "make edits?": {},
	"read": {}, "read_file": {}, "read file": {}, "list files": {}, "search files": {},
	"grep": {}, "rg": {}, "ripgrep": {}, "find": {}, "ls": {}, "glob": {},
	"run_code": {}, "use tool?": {}, "grant permissions?": {}, "additional sandbox permissions": {}, "allow network access?": {},
}

func isGenericPermissionTitle(title string) bool {
	_, ok := genericPermissionTitles[strings.ToLower(strings.TrimSpace(title))]
	return ok
}

func permissionTargetSummary(rawInput string) string {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return ""
	}
	var parsed any
	if json.Unmarshal([]byte(trimmed), &parsed) != nil {
		return cleanSingleLineText(trimmed, maxPermissionTargetRunes)
	}
	return extractTargetFromValue(parsed)
}

func extractTargetFromValue(parsed any) string {
	m, ok := parsed.(map[string]any)
	if !ok {
		if s, ok := parsed.(string); ok {
			return cleanSingleLineText(s, maxPermissionTargetRunes)
		}
		return ""
	}
	for _, key := range []string{"command", "cmd", "script", "code"} {
		if val := extractCommandField(m[key]); val != "" {
			return cleanSingleLineText(val, maxPermissionTargetRunes)
		}
	}
	if target := firstNonEmptyStringField(m, "path", "file_path", "filePath", "target_file", "notebook_path", "inputPath"); target != "" {
		return target
	}
	if locPath := firstNestedPath(m["locations"]); locPath != "" {
		return cleanSingleLineText(locPath, maxPermissionTargetRunes)
	}
	if diffPath := firstNestedPath(m["diffs"]); diffPath != "" {
		return cleanSingleLineText(diffPath, maxPermissionTargetRunes)
	}
	if netTarget := firstNonEmptyStringField(m, "url", "host"); netTarget != "" {
		return netTarget
	}
	if nested := stringValue(m["input"]); nested != "" {
		return permissionTargetSummary(nested)
	}
	return ""
}

func firstNonEmptyStringField(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if val := cleanSingleLineText(stringValue(m[key]), maxPermissionTargetRunes); val != "" {
			return val
		}
	}
	return ""
}

func extractCommandField(value any) string {
	switch v := value.(type) {
	case string:
		return firstNonEmptyLine(v)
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

func firstNonEmptyLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func firstNestedPath(raw any) string {
	items, ok := raw.([]any)
	if !ok {
		return ""
	}
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if path := stringValue(entry["path"]); path != "" {
			return path
		}
	}
	return ""
}

func nestedMap(root map[string]any, keys ...string) (map[string]any, bool) {
	curr := root
	for _, k := range keys {
		next, ok := curr[k].(map[string]any)
		if !ok {
			return nil, false
		}
		curr = next
	}
	return curr, true
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func stripReasonPrefix(text string) string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) >= 7 && strings.EqualFold(trimmed[:7], "reason:") {
		return strings.TrimSpace(trimmed[7:])
	}
	return trimmed
}

func cleanSingleLineText(raw string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	runes := []rune(joined)
	if maxRunes > 0 && len(runes) > maxRunes {
		return strings.TrimSpace(string(runes[:maxRunes])) + "…"
	}
	return joined
}

func truncateUTF8Bytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}
