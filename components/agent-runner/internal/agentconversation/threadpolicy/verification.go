package threadpolicy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	MaxVerificationEntries = 8
	MaxVerificationNameLen = 120
)

// ObservedTool 聚合单次 ACP 工具调用的关键观测字段，供交付验证提取使用。
type ObservedTool struct {
	ToolID   string
	Sequence uint64
	Title    string
	Status   string
	Kind     string
	Input    string
	MCP      *native.MCPToolIdentity
}

type toolDisplayPayload struct {
	Kind  string `json:"kind"`
	Input string `json:"input"`
}

var segmentSplitter = regexp.MustCompile(`(?:&&|\|\||;|\n)+`)

var directVerificationTools = map[string]bool{
	"vitest": true, "jest": true, "pytest": true, "py.test": true,
	"tsc": true, "eslint": true, "golangci-lint": true, "playwright": true, "cypress": true,
}

var verificationSubcommands = map[string]map[string]bool{
	"go":      {"test": true, "vet": true, "build": true},
	"cargo":   {"test": true, "check": true, "clippy": true, "build": true},
	"mvn":     {"test": true, "check": true, "verify": true, "build": true},
	"mvnw":    {"test": true, "check": true, "verify": true, "build": true},
	"gradle":  {"test": true, "check": true, "verify": true, "build": true},
	"gradlew": {"test": true, "check": true, "verify": true, "build": true},
}

var nodeVerificationScripts = map[string]bool{
	"test": true, "check": true, "lint": true, "typecheck": true, "build": true,
}

var makeVerificationTargets = map[string]bool{
	"test": true, "check": true, "verify": true, "verify-heavy": true, "lint": true, "build": true,
}

// MergeObservedToolEvent 将稀疏 ACP 工具事件按时间顺序归并到同一 toolID 记录。
func MergeObservedToolEvent(rec *ObservedTool, ev native.Event) {
	rec.Sequence = ev.Sequence
	if strings.TrimSpace(ev.Title) != "" {
		rec.Title = ev.Title
	}
	if ev.Status != "" {
		rec.Status = ev.Status
	}
	if ev.MCP != nil {
		rec.MCP = ev.MCP
	}
	if len(ev.Data) == 0 {
		return
	}
	var payload toolDisplayPayload
	if json.Unmarshal(ev.Data, &payload) != nil {
		return
	}
	if payload.Kind != "" {
		rec.Kind = payload.Kind
	}
	if payload.Input != "" {
		rec.Input = payload.Input
	}
}

// SummarizeVerifications 从已观测工具集合提取真实测试、构建与静态检查结果。
func SummarizeVerifications(turnID string, records map[string]*ObservedTool, order []string) []api.DeliveryVerification {
	deduped := map[string]api.DeliveryVerification{}
	dedupOrder := make([]string, 0, MaxVerificationEntries)
	for _, toolID := range order {
		rec := records[toolID]
		status, ok := verificationStatus(rec)
		if !ok {
			continue
		}
		cmd, isCmd := extractVerificationCommand(rec)
		if !isCmd {
			continue
		}
		entry := api.DeliveryVerification{
			Name:        truncateVerificationName(cmd),
			Status:      status,
			EvidenceRef: fmt.Sprintf("turn:%s/event:%d", turnID, rec.Sequence),
		}
		key := strings.ToLower(entry.Name)
		if _, exists := deduped[key]; !exists {
			dedupOrder = append(dedupOrder, key)
		}
		deduped[key] = entry
	}
	if len(dedupOrder) == 0 {
		return nil
	}
	if len(dedupOrder) > MaxVerificationEntries {
		dedupOrder = dedupOrder[len(dedupOrder)-MaxVerificationEntries:]
	}
	out := make([]api.DeliveryVerification, 0, len(dedupOrder))
	for _, key := range dedupOrder {
		out = append(out, deduped[key])
	}
	return out
}

func verificationStatus(rec *ObservedTool) (string, bool) {
	if rec == nil || rec.MCP != nil {
		return "", false
	}
	switch rec.Status {
	case "completed":
		return "passed", true
	case "failed":
		return "failed", true
	default:
		return "", false
	}
}

func extractVerificationCommand(rec *ObservedTool) (string, bool) {
	cmd := extractCommandFromInput(rec.Input)
	if rec.Kind != "execute" && cmd == "" {
		return "", false
	}
	if cmd == "" {
		cmd = strings.TrimSpace(rec.Title)
	}
	cmd = strings.Join(strings.Fields(cmd), " ")
	if cmd == "" || !IsVerificationCommand(cmd) {
		return "", false
	}
	return cmd, true
}

func extractCommandFromInput(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return trimmed
	}
	var obj map[string]any
	if json.Unmarshal([]byte(trimmed), &obj) != nil {
		return ""
	}
	for _, field := range []string{"command", "cmd", "script"} {
		if val, ok := obj[field].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// IsVerificationCommand 判断单行 shell 命令是否包含测试、静态检查或构建验证动作。
func IsVerificationCommand(cmd string) bool {
	for _, segment := range segmentSplitter.Split(cmd, -1) {
		if isVerificationSegment(strings.TrimSpace(segment)) {
			return true
		}
	}
	return false
}

func verificationRunner(bin string) func([]string) bool {
	switch bin {
	case "make":
		return isMakeVerification
	case "npm", "pnpm", "yarn", "bun":
		return isNodeVerificationArgs
	case "npx", "pnpx", "bunx":
		return isExecRunnerVerification
	case "python", "python3":
		return isPythonVerification
	default:
		return nil
	}
}

func isExecRunnerVerification(args []string) bool {
	return len(args) > 0 && isVerificationSegment(strings.Join(args, " "))
}

func isPythonVerification(args []string) bool {
	return len(args) >= 2 && args[0] == "-m" && (args[1] == "pytest" || args[1] == "unittest")
}

func isVerificationSegment(segment string) bool {
	fields := stripLeadingEnvAssignments(strings.Fields(strings.ToLower(segment)))
	if len(fields) == 0 {
		return false
	}
	bin := baseExecutable(fields[0])
	args := fields[1:]
	if directVerificationTools[bin] {
		return true
	}
	if subs, ok := verificationSubcommands[bin]; ok {
		return hasMatchingSubcommand(args, subs)
	}
	if matcher := verificationRunner(bin); matcher != nil {
		return matcher(args)
	}
	return false
}

func stripLeadingEnvAssignments(fields []string) []string {
	for len(fields) > 0 && strings.Contains(fields[0], "=") && !strings.HasPrefix(fields[0], "-") {
		fields = fields[1:]
	}
	return fields
}

func baseExecutable(token string) string {
	bin := strings.TrimPrefix(token, "./")
	if idx := strings.LastIndex(bin, "/"); idx >= 0 {
		return bin[idx+1:]
	}
	return bin
}

func hasMatchingSubcommand(args []string, allowed map[string]bool) bool {
	for _, a := range args {
		if allowed[a] {
			return true
		}
	}
	return false
}

func isMakeVerification(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		return makeVerificationTargets[a] || strings.HasPrefix(a, "test-")
	}
	return false
}

func isNodeVerificationArgs(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--dir" || a == "-C" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") || a == "run" {
			continue
		}
		if a == "exec" && i+1 < len(args) {
			return isVerificationSegment(strings.Join(args[i+1:], " "))
		}
		return isNodeVerificationScript(a)
	}
	return false
}

func isNodeVerificationScript(script string) bool {
	if nodeVerificationScripts[script] {
		return true
	}
	return strings.HasPrefix(script, "test:") || strings.HasPrefix(script, "build:") || strings.HasPrefix(script, "check:")
}

func truncateVerificationName(cmd string) string {
	if len(cmd) <= MaxVerificationNameLen {
		return cmd
	}
	end := MaxVerificationNameLen - 3
	for end > 0 && !utf8.RuneStart(cmd[end]) {
		end--
	}
	return cmd[:end] + "..."
}
