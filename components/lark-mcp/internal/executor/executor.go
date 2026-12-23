package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/skills"
	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
	"github.com/larksuite/cli/cmd"
	"github.com/larksuite/cli/errs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxOutputBytes = 1 << 20

type Executor struct {
	registry *catalog.Registry
	skills   *skills.Catalog
	proxy    *runtimeext.LoopbackProxy
}

func New(registry *catalog.Registry, skillCatalog *skills.Catalog, proxy *runtimeext.LoopbackProxy) *Executor {
	return &Executor{
		registry: registry,
		skills:   skillCatalog,
		proxy:    proxy,
	}
}

func (e *Executor) Call(ctx context.Context, callCtx runtimeext.CallContext, toolName string, rawArgs json.RawMessage) *mcp.CallToolResult {
	if !e.registry.AllowToolCall(toolName, callCtx) {
		return errorResult("tool %q is not permitted in the current scope or policy", toolName)
	}
	switch toolName {
	case catalog.ToolConnectionsList:
		return e.handleConnectionsList(callCtx)
	case catalog.ToolSkillRead:
		return e.handleSkillRead(rawArgs)
	case catalog.ToolAPISchema:
		return e.handleAPISchema(ctx, callCtx, rawArgs)
	case catalog.ToolAPICall:
		return e.handleAPICall(ctx, callCtx, rawArgs)
	}
	sc, ok := e.registry.Lookup(toolName)
	if !ok {
		return errorResult("unknown tool %q", toolName)
	}
	if errRes := ensureAuthorizedConnection(callCtx); errRes != nil {
		return errRes
	}
	argsMap, err := decodeArgs(rawArgs)
	if err != nil {
		return errorResult("invalid tool arguments: %v", err)
	}
	argv := []string{sc.Service, sc.Command, "--as", "user", "--format", "json"}
	flagArgs, err := buildShortcutFlagArgs(sc, argsMap)
	if err != nil {
		return errorResult("invalid flag argument: %v", err)
	}
	argv = append(argv, flagArgs...)
	return e.executeAuthorizedCommand(ctx, callCtx, argv)
}

type jsonValue = any
type jsonObject = map[string]jsonValue

type connectionsListPayload struct {
	Connections           any    `json:"connections"`
	AuthorizationGuidance string `json:"authorization_guidance,omitempty"`
}

type skillsListPayload struct {
	Skills []string `json:"skills"`
}

type authRequiredPayload struct {
	Error                 string `json:"error"`
	Reason                string `json:"reason,omitempty"`
	Connections           any    `json:"connections"`
	AuthorizationGuidance string `json:"authorization_guidance,omitempty"`
}

type larkErrorPayload struct {
	Error                 string   `json:"error"`
	Subtype               string   `json:"subtype,omitempty"`
	Message               string   `json:"message"`
	MissingScopes         []string `json:"missing_scopes,omitempty"`
	AuthorizationGuidance string   `json:"authorization_guidance,omitempty"`
	Output                string   `json:"output,omitempty"`
}

func (e *Executor) handleConnectionsList(callCtx runtimeext.CallContext) *mcp.CallToolResult {
	payload := connectionsListPayload{
		Connections:           callCtx.Connections,
		AuthorizationGuidance: callCtx.AuthorizationGuidance,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return errorResult("marshal connections failed: %v", err)
	}
	return textResult(string(raw), false)
}

func (e *Executor) handleSkillRead(rawArgs json.RawMessage) *mcp.CallToolResult {
	var in struct {
		SkillName string `json:"skill_name"`
		Path      string `json:"path"`
	}
	if len(bytes.TrimSpace(rawArgs)) > 0 {
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResult("invalid skill_read arguments: %v", err)
		}
	}
	name := strings.TrimSpace(in.SkillName)
	if name == "" {
		raw, _ := json.MarshalIndent(skillsListPayload{
			Skills: e.skills.Names(),
		}, "", "  ")
		return textResult(string(raw), false)
	}
	if name == "lark-apps" {
		return errorResult("skill %q is unavailable in Fusion", name)
	}
	relPath := strings.TrimSpace(in.Path)
	if relPath == "" {
		relPath = "SKILL.md"
	}
	content, _, ok := e.skills.Read(name, relPath)
	if !ok {
		return errorResult("skill %q (%s) was not found", name, relPath)
	}
	return textResult(string(content), false)
}

func (e *Executor) handleAPISchema(ctx context.Context, callCtx runtimeext.CallContext, rawArgs json.RawMessage) *mcp.CallToolResult {
	var in struct {
		Path string `json:"path"`
	}
	if len(bytes.TrimSpace(rawArgs)) > 0 {
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResult("invalid api_schema arguments: %v", err)
		}
	}
	p := strings.TrimSpace(in.Path)
	if p == "apps" || strings.HasPrefix(p, "apps.") {
		return errorResult("apps API domain is disabled in Fusion")
	}
	argv := []string{"schema"}
	if p != "" {
		argv = append(argv, p)
	}
	return e.runInProcess(ctx, callCtx, argv)
}

type apiCallArgs struct {
	Method  string     `json:"method"`
	Path    string     `json:"path"`
	Params  jsonObject `json:"params"`
	Data    jsonObject `json:"data"`
	File    string     `json:"file"`
	Output  string     `json:"output"`
	PageAll bool       `json:"page_all"`
	PageSz  int        `json:"page_size"`
}

func (e *Executor) handleAPICall(ctx context.Context, callCtx runtimeext.CallContext, rawArgs json.RawMessage) *mcp.CallToolResult {
	if callCtx.Shared {
		return errorResult("lark_api_call is disabled in shared group mode")
	}
	if errRes := ensureAuthorizedConnection(callCtx); errRes != nil {
		return errRes
	}
	var in apiCallArgs
	if err := json.Unmarshal(rawArgs, &in); err != nil {
		return errorResult("invalid api_call arguments: %v", err)
	}
	argv, errMsg := buildRawAPICLIArgs(in)
	if errMsg != "" {
		return errorResult("%s", errMsg)
	}
	return e.executeAuthorizedCommand(ctx, callCtx, argv)
}

func buildRawAPICLIArgs(in apiCallArgs) ([]string, string) {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	apiPath := strings.TrimSpace(in.Path)
	if method == "" || apiPath == "" {
		return nil, "method and path are required"
	}
	lowerPath := strings.ToLower(apiPath)
	if strings.HasPrefix(lowerPath, "/open-apis/spark/") || strings.Contains(lowerPath, "/apps/") {
		return nil, "apps API domain is disabled in Fusion"
	}
	argv := []string{"api", method, apiPath, "--as", "user", "--format", "json"}
	argv = appendJSONFlag(argv, "--params", in.Params)
	argv = appendJSONFlag(argv, "--data", in.Data)
	if fileRef := strings.TrimSpace(in.File); fileRef != "" {
		argv = append(argv, "--file", fileRef)
	}
	if outRef := strings.TrimSpace(in.Output); outRef != "" {
		argv = append(argv, "--output", outRef)
	}
	if in.PageAll {
		argv = append(argv, "--page-all")
	}
	if in.PageSz > 0 {
		argv = append(argv, "--page-size", strconv.Itoa(in.PageSz))
	}
	return argv, ""
}

func appendJSONFlag(argv []string, flag string, obj jsonObject) []string {
	if len(obj) == 0 {
		return argv
	}
	raw, _ := json.Marshal(obj)
	return append(argv, flag, string(raw))
}

func (e *Executor) executeAuthorizedCommand(ctx context.Context, callCtx runtimeext.CallContext, argv []string) *mcp.CallToolResult {
	if e.proxy == nil {
		return errorResult("internal proxy is not initialized")
	}
	nonce, unregister, err := e.proxy.RegisterRequest(cliapi.Access{
		Provider:    callCtx.Provider,
		Token:       callCtx.UserAccessToken,
		GroupChatID: callCtx.GroupChatID,
		Shared:      callCtx.Shared,
	})
	if err != nil {
		return errorResult("register request context failed: %v", err)
	}
	defer unregister()
	callCtx.RequestNonce = nonce
	reqCtx := runtimeext.WithCallContext(ctx, callCtx)
	return e.runInProcess(reqCtx, callCtx, argv)
}

func (e *Executor) runInProcess(ctx context.Context, callCtx runtimeext.CallContext, argv []string) *mcp.CallToolResult {
	inv, err := cmd.BootstrapInvocationContext(nil)
	if err != nil {
		return errorResult("bootstrap invocation context failed: %v", err)
	}
	var stdout, stderr cappedBuffer
	stdout.limit = maxOutputBytes
	stderr.limit = maxOutputBytes
	root := cmd.Build(
		ctx,
		inv,
		cmd.WithInvocationArgs(argv),
		cmd.WithIO(strings.NewReader(""), &stdout, &stderr),
		cmd.HideProfile(true),
		cmd.ConcealRestrictedCommands(),
		cmd.WithoutPlugins(),
		cmd.WithoutStrictMode(),
	)
	runErr := root.ExecuteContext(ctx)
	outText := redactSecrets(strings.TrimSpace(stdout.String()), callCtx)
	errText := redactSecrets(strings.TrimSpace(stderr.String()), callCtx)
	if runErr != nil {
		return formatCommandError(runErr, outText, errText, callCtx)
	}
	if outText == "" {
		outText = errText
	}
	return textResult(outText, false)
}

func ensureAuthorizedConnection(callCtx runtimeext.CallContext) *mcp.CallToolResult {
	if strings.TrimSpace(callCtx.UserAccessToken) != "" && strings.TrimSpace(callCtx.AppID) != "" {
		return nil
	}
	payload := authRequiredPayload{
		Error:                 "lark_authorization_required",
		Reason:                callCtx.AuthRequiredReason,
		Connections:           callCtx.Connections,
		AuthorizationGuidance: callCtx.AuthorizationGuidance,
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return textResult(string(raw), true)
}

func decodeArgs(raw json.RawMessage) (jsonObject, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return jsonObject{}, nil
	}
	var m jsonObject
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func buildShortcutFlagArgs(sc catalog.CompiledShortcut, args jsonObject) ([]string, error) {
	out := make([]string, 0, len(args)*2)
	for rawKey, val := range args {
		if val == nil {
			continue
		}
		key := strings.NewReplacer("-", "_", ".", "_").Replace(rawKey)
		if key == "connection_id" {
			continue
		}
		spec, ok := sc.Flags[key]
		if !ok {
			return nil, fmt.Errorf("unknown parameter %q", rawKey)
		}
		tokens, err := encodeFlagTokens(spec, val)
		if err != nil {
			return nil, err
		}
		out = append(out, tokens...)
	}
	return out, nil
}

func encodeFlagTokens(spec catalog.FlagSpec, val jsonValue) ([]string, error) {
	flagPrefix := "--" + spec.CLIFlag
	switch typed := val.(type) {
	case bool:
		return []string{flagPrefix + "=" + strconv.FormatBool(typed)}, nil
	case float64:
		if spec.Type == "int" {
			return []string{flagPrefix, strconv.FormatInt(int64(typed), 10)}, nil
		}
		return []string{flagPrefix, strconv.FormatFloat(typed, 'f', -1, 64)}, nil
	case string:
		return []string{flagPrefix, typed}, nil
	case []jsonValue:
		return encodeSliceFlagTokens(flagPrefix, spec.JSONBody, typed)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil, err
		}
		return []string{flagPrefix, string(encoded)}, nil
	}
}

func encodeSliceFlagTokens(flagPrefix string, asJSONBody bool, list []jsonValue) ([]string, error) {
	if asJSONBody {
		encoded, err := json.Marshal(list)
		if err != nil {
			return nil, err
		}
		return []string{flagPrefix, string(encoded)}, nil
	}
	tokens := make([]string, 0, len(list)*2)
	for _, item := range list {
		tokens = append(tokens, flagPrefix, formatScalar(item))
	}
	return tokens, nil
}

func formatScalar(v any) string {
	switch tv := v.(type) {
	case string:
		return tv
	case float64:
		return strconv.FormatFloat(tv, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(tv)
	default:
		b, _ := json.Marshal(tv)
		return string(b)
	}
}

func formatCommandError(err error, outText, errText string, callCtx runtimeext.CallContext) *mcp.CallToolResult {
	var permErr *errs.PermissionError
	if errors.As(err, &permErr) && permErr != nil {
		payload := larkErrorPayload{
			Error:                 "lark_permission_required",
			Subtype:               string(permErr.Subtype),
			Message:               redactSecrets(permErr.Error(), callCtx),
			MissingScopes:         permErr.MissingScopes,
			AuthorizationGuidance: callCtx.AuthorizationGuidance,
			Output:                outText,
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return textResult(string(raw), true)
	}
	var authErr *errs.AuthenticationError
	if errors.As(err, &authErr) && authErr != nil {
		payload := larkErrorPayload{
			Error:                 "lark_authentication_required",
			Subtype:               string(authErr.Subtype),
			Message:               redactSecrets(authErr.Error(), callCtx),
			AuthorizationGuidance: callCtx.AuthorizationGuidance,
			Output:                outText,
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return textResult(string(raw), true)
	}
	msg := redactSecrets(err.Error(), callCtx)
	if errText != "" && !strings.Contains(msg, errText) {
		msg = msg + "\n" + errText
	}
	if outText != "" {
		msg = msg + "\n" + outText
	}
	return textResult(msg, true)
}

func redactSecrets(text string, callCtx runtimeext.CallContext) string {
	for _, secret := range []string{callCtx.UserAccessToken, callCtx.FileBridgeToken, callCtx.FileBridgeURL, callCtx.RequestNonce} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}

func errorResult(format string, args ...any) *mcp.CallToolResult {
	return textResult(fmt.Sprintf(format, args...), true)
}

func textResult(text string, isErr bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: isErr,
	}
}

type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:remaining])
			b.truncated = true
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return b.buf.String() + "\n[output truncated at 1 MiB]"
	}
	return b.buf.String()
}
