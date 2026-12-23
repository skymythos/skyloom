package workspaceagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	localConnectorMaxOutputBytes = 256 << 10
	localConnectorMaxOutputChars = 64 << 10
)

type localConnectorTurnContext struct {
	companion       bool
	status          localconnector.Status
	targets         []api.LocalDirectoryBinding
	explicitlyBound bool
}

func (w *Worker) localConnectorCapabilities(ctx context.Context, principal iam.Principal, run native.RunRequest, turn Turn, conv api.Conversation) ([]agentruntime.RuntimeTool, string) {
	if w == nil || w.config.LocalConnector == nil || localGroupExecution(ctx, turn) {
		return nil, ""
	}
	status, err := w.config.LocalConnector.Status(ctx, principal.SubjectID)
	if err != nil || status.EnvironmentTier != localconnector.TierCompanion {
		return nil, ""
	}
	lcCtx := w.buildLocalConnectorContext(ctx, principal, run.WorkspaceID, conv, status)
	tools, buildErr := w.buildLocalConnectorTools(principal, turn, lcCtx)
	if buildErr != nil {
		return nil, ""
	}
	return tools, formatLocalConnectorPrompt(lcCtx, run.RuntimeID)
}

func (w *Worker) loadProjectBindings(ctx context.Context, principal iam.Principal, workspaceID, projectID string) (api.Project, bool) {
	if projectID == "" {
		return api.Project{}, false
	}
	repo, ok := w.config.Repository.(projectRepository)
	if !ok {
		return api.Project{}, false
	}
	raw, err := repo.CallProject(ctx, principal.SubjectID, api.Request{Operation: "project.get", WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil {
		return api.Project{}, false
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil {
		return api.Project{}, false
	}
	return project, true
}

func (w *Worker) buildLocalConnectorContext(ctx context.Context, principal iam.Principal, workspaceID string, conv api.Conversation, status localconnector.Status) localConnectorTurnContext {
	out := localConnectorTurnContext{companion: true, status: status}
	if project, ok := w.loadProjectBindings(ctx, principal, workspaceID, conv.ProjectID); ok {
		if len(project.LocalDirectories) > 0 {
			out.targets = reconcileBoundLocalDirectories(project.LocalDirectories, status.DispatchedDirectories)
			out.explicitlyBound = true
			return out
		}
		if len(project.Repositories) > 0 {
			return out
		}
	}
	if len(conv.LocalDirectories) > 0 {
		out.targets = reconcileBoundLocalDirectories(conv.LocalDirectories, status.DispatchedDirectories)
		out.explicitlyBound = true
		return out
	}
	if len(conv.Repositories) == 0 {
		out.targets = dispatchedAsBindings(status.DispatchedDirectories)
	}
	return out
}

func reconcileBoundLocalDirectories(bound []api.LocalDirectoryBinding, dispatched []localconnector.DispatchedDirectory) []api.LocalDirectoryBinding {
	out := make([]api.LocalDirectoryBinding, 0, len(bound))
	for _, b := range bound {
		key := normalizeLocalDirectoryKey(b.Path)
		matched := b
		for _, d := range dispatched {
			if normalizeLocalDirectoryKey(d.Path) == key {
				matched = api.LocalDirectoryBinding{ID: d.ID, Path: d.Path, Label: d.Label, Branch: d.Branch}
				break
			}
		}
		out = append(out, matched)
	}
	return out
}

func dispatchedAsBindings(dirs []localconnector.DispatchedDirectory) []api.LocalDirectoryBinding {
	out := make([]api.LocalDirectoryBinding, 0, len(dirs))
	for _, d := range dirs {
		out = append(out, api.LocalDirectoryBinding{ID: d.ID, Path: d.Path, Label: d.Label, Branch: d.Branch})
	}
	return out
}

func (w *Worker) buildLocalConnectorTools(principal iam.Principal, turn Turn, lcCtx localConnectorTurnContext) ([]agentruntime.RuntimeTool, error) {
	defs := localConnectorToolDefinitions()
	return agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.WorkspaceID != turn.WorkspaceID || call.TurnID != turn.ID {
			return nil, ErrForbidden
		}
		return w.executeLocalConnectorTool(ctx, principal, turn, lcCtx, call)
	}))
}

func localConnectorToolDefinitions() []agentruntime.RuntimeToolDefinition {
	return []agentruntime.RuntimeToolDefinition{
		{
			Kind: agentruntime.RuntimeToolQuery, Name: "local_connector_workspaces", Version: "v1",
			Description:  "查询当前本机 local-connector 在线状态、当前会话/项目优先绑定的本机工程目录以及全部已授权目录。",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["state","online","activeWorkspaces","dispatchedDirectories"],"properties":{"state":{"type":"string"},"online":{"type":"boolean"},"deviceName":{"type":"string"},"os":{"type":"string"},"arch":{"type":"string"},"activeWorkspaces":{"type":"array","items":{"type":"object"}},"dispatchedDirectories":{"type":"array","items":{"type":"object"}}},"additionalProperties":false}`),
			Timeout:      15 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolQuery, Name: "local_connector_list_files", Version: "v1",
			Description:  "列出本机授权工程目录下的文件和子目录（只读）。省略 directoryId 时默认使用当前生效的首个本机工程目录。",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"directoryId":{"type":"string","maxLength":4096},"path":{"type":"string","maxLength":4096}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","path","exitCode","output"],"properties":{"directoryId":{"type":"string"},"path":{"type":"string"},"exitCode":{"type":"integer"},"output":{"type":"string"},"stderr":{"type":"string"}},"additionalProperties":false}`),
			Timeout:      30 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolQuery, Name: "local_connector_read_file", Version: "v1",
			Description:  "读取本机授权工程目录内的文件内容（只读）。path 相对于工程目录根，或传授权目录下的完整本机路径。",
			InputSchema:  json.RawMessage(`{"type":"object","required":["path"],"properties":{"directoryId":{"type":"string","maxLength":4096},"path":{"type":"string","minLength":1,"maxLength":4096}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","path","content"],"properties":{"directoryId":{"type":"string"},"path":{"type":"string"},"content":{"type":"string"}},"additionalProperties":false}`),
			Timeout:      30 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolQuery, Name: "local_connector_search_text", Version: "v1",
			Description:  "在本机授权工程目录内搜索文本（只读，自动跳过 .git、node_modules 与敏感凭据文件）。",
			InputSchema:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"directoryId":{"type":"string","maxLength":4096},"query":{"type":"string","minLength":1,"maxLength":1024},"maxMatches":{"type":"integer","minimum":1,"maximum":200}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","matches"],"properties":{"directoryId":{"type":"string"},"matches":{"type":"array","items":{"type":"object"}}},"additionalProperties":false}`),
			Timeout:      30 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolQuery, Name: "local_connector_git_status", Version: "v1",
			Description:  "查看本机授权工程目录的 git status --short --branch（只读）。",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"directoryId":{"type":"string","maxLength":4096}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","output"],"properties":{"directoryId":{"type":"string"},"output":{"type":"string"}},"additionalProperties":false}`),
			Timeout:      30 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolQuery, Name: "local_connector_git_diff", Version: "v1",
			Description:  "查看本机授权工程目录的 git diff（只读）。",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"directoryId":{"type":"string","maxLength":4096}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","output"],"properties":{"directoryId":{"type":"string"},"output":{"type":"string"}},"additionalProperties":false}`),
			Timeout:      30 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolCommand, Name: "local_connector_write_file", Version: "v1",
			Description:  "在本机授权工程目录内写入文件（受本机安全红线限制，禁止写入 .env 与私钥文件）。",
			InputSchema:  json.RawMessage(`{"type":"object","required":["path","content"],"properties":{"directoryId":{"type":"string","maxLength":4096},"path":{"type":"string","minLength":1,"maxLength":4096},"content":{"type":"string"}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","path","written"],"properties":{"directoryId":{"type":"string"},"path":{"type":"string"},"written":{"type":"boolean"}},"additionalProperties":false}`),
			Timeout:      30 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
		{
			Kind: agentruntime.RuntimeToolCommand, Name: "local_connector_exec", Version: "v1",
			Description:  "在本机授权工程目录内执行命令（如测试、构建、git 操作，复用本机编译器与依赖，支持断网恢复重附着与最长 1 小时等待，遵守安全红线）。",
			InputSchema:  json.RawMessage(`{"type":"object","required":["command"],"properties":{"directoryId":{"type":"string","maxLength":4096},"command":{"type":"string","minLength":1,"maxLength":512},"args":{"type":"array","maxItems":64,"items":{"type":"string","maxLength":4096}}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["directoryId","exitCode","stdout","stderr"],"properties":{"directoryId":{"type":"string"},"exitCode":{"type":"integer"},"stdout":{"type":"string"},"stderr":{"type":"string"}},"additionalProperties":false}`),
			Timeout:      time.Hour, MaxOutputBytes: localConnectorMaxOutputBytes, Interaction: agentruntime.RuntimeInteractionDurableJob,
		},
		{
			Kind: agentruntime.RuntimeToolCommand, Name: "local_connector_browser", Version: "v1",
			Description:  "操控用户本机 Chrome 浏览器（直连 localhost 与用户本机网络）。支持 tabs（列出全部标签页 targetId）、observe（返回带 @sN:e1 快照代次标记的可交互元素快照）、navigate、click（传 ref=\"@sN:e1\"/selector/坐标）、type、key、scroll 与 screenshot；可选 targetId 在后台定向操作指定标签页。",
			InputSchema:  json.RawMessage(`{"type":"object","required":["action"],"properties":{"action":{"type":"string","enum":["tabs","observe","navigate","click","type","key","scroll","screenshot"]},"targetId":{"type":"string","maxLength":256},"url":{"type":"string","maxLength":8192},"ref":{"type":"string","maxLength":64},"selector":{"type":"string","maxLength":2048},"role":{"type":"string","maxLength":128},"name":{"type":"string","maxLength":2048},"text":{"type":"string","maxLength":16384},"key":{"type":"string","maxLength":128},"x":{"type":"number"},"y":{"type":"number"},"deltaX":{"type":"number"},"deltaY":{"type":"number"},"screenshot":{"type":"boolean"}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["action"],"properties":{"action":{"type":"string"},"targetId":{"type":"string"},"url":{"type":"string"},"title":{"type":"string"},"snapshotId":{"type":"string"},"snapshot":{"type":"string"},"screenshot":{"type":"string"},"mimeType":{"type":"string"},"tabs":{"type":"array","items":{"type":"object"}}},"additionalProperties":false}`),
			Timeout:      60 * time.Second, MaxOutputBytes: localConnectorMaxOutputBytes,
		},
	}
}

func (w *Worker) executeLocalConnectorTool(ctx context.Context, principal iam.Principal, turn Turn, lcCtx localConnectorTurnContext, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	status, err := w.config.LocalConnector.Status(ctx, principal.SubjectID)
	if err != nil {
		return nil, err
	}
	if status.EnvironmentTier == localconnector.TierWorkstation {
		return nil, fmt.Errorf("当前已处于完全体云电脑，本机 local-connector 已停用: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	if call.Name == "local_connector_workspaces__v1" {
		return marshalWorkspacesResult(status, lcCtx)
	}
	if call.Name == "local_connector_exec__v1" {
		if status.State == localconnector.StateUnpaired {
			return nil, localConnectorOfflineError(status)
		}
		return w.execLocalCommand(ctx, principal.SubjectID, turn, status, lcCtx, call)
	}
	if status.State != localconnector.StateOnline {
		return nil, localConnectorOfflineError(status)
	}
	switch call.Name {
	case "local_connector_list_files__v1":
		return w.execLocalListFiles(ctx, principal.SubjectID, status, lcCtx, call.Arguments)
	case "local_connector_read_file__v1":
		return w.execLocalReadFile(ctx, principal.SubjectID, status, lcCtx, call.Arguments)
	case "local_connector_search_text__v1":
		return w.execLocalSearchText(ctx, principal.SubjectID, status, lcCtx, call.Arguments)
	case "local_connector_git_status__v1", "local_connector_git_diff__v1":
		return w.execLocalGit(ctx, principal.SubjectID, status, lcCtx, call.Name, call.Arguments)
	default:
		return w.execLocalConnectorMutation(ctx, principal.SubjectID, turn, status, lcCtx, call)
	}
}

func (w *Worker) execLocalConnectorMutation(ctx context.Context, userID string, turn Turn, status localconnector.Status, lcCtx localConnectorTurnContext, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	switch call.Name {
	case "local_connector_write_file__v1":
		return w.execLocalWriteFile(ctx, userID, turn, status, lcCtx, call.Arguments)
	case "local_connector_browser__v1":
		return w.execLocalBrowser(ctx, userID, turn, call.Arguments)
	default:
		return nil, ErrInvalid
	}
}

func (w *Worker) execLocalBrowser(ctx context.Context, userID string, turn Turn, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Action string `json:"action"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Action) == "" {
		return nil, ErrInvalid
	}
	if turn.WorkMode == WorkModePlan && in.Action != "tabs" && in.Action != "observe" && in.Action != "screenshot" {
		return nil, fmt.Errorf("当前处于计划只读模式，仅允许 tabs、observe 或 screenshot 查看本机浏览器: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		return nil, ErrInvalid
	}
	out, err := w.relayJSON(ctx, userID, "browser.action", payload)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func localConnectorOfflineError(status localconnector.Status) error {
	if status.State == localconnector.StateUnpaired {
		return fmt.Errorf("用户尚未配对本机 local-connector，请在界面左下角或开发机设置中完成配对并授权目录: %w", agentruntime.ErrRuntimeToolLocalConnectorUnavailable)
	}
	return fmt.Errorf("本机 local-connector 当前离线，请提示用户唤醒电脑并启动 SkyBot 本机客户端: %w", agentruntime.ErrRuntimeToolLocalConnectorUnavailable)
}

func marshalWorkspacesResult(status localconnector.Status, lcCtx localConnectorTurnContext) (json.RawMessage, error) {
	active := lcCtx.targets
	if active == nil {
		active = []api.LocalDirectoryBinding{}
	}
	dispatched := status.DispatchedDirectories
	if dispatched == nil {
		dispatched = []localconnector.DispatchedDirectory{}
	}
	return json.Marshal(map[string]any{
		"state":                 status.State,
		"online":                status.Online,
		"deviceName":            status.DeviceName,
		"os":                    status.OS,
		"arch":                  status.Arch,
		"activeWorkspaces":      active,
		"dispatchedDirectories": dispatched,
	})
}

func (w *Worker) execLocalListFiles(ctx context.Context, userID string, status localconnector.Status, lcCtx localConnectorTurnContext, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		DirectoryID string `json:"directoryId"`
		Path        string `json:"path"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil, ErrInvalid
	}
	wsID, relPath, err := resolveTargetWorkspaceAndRelPath(status, lcCtx, in.DirectoryID, in.Path, true)
	if err != nil {
		return nil, err
	}
	cmd, args, err := buildListDirCommand(status.OS, relPath)
	if err != nil {
		return nil, err
	}
	res, err := w.relayExec(ctx, userID, wsID, cmd, args)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"directoryId": wsID, "path": relPath, "exitCode": res.ExitCode,
		"output": truncateLocalOutput(res.Stdout), "stderr": truncateLocalOutput(res.Stderr),
	})
}

func buildListDirCommand(osName, relPath string) (string, []string, error) {
	if relPath == "" {
		relPath = "."
	}
	if strings.ContainsAny(relPath, "\x00\r\n;|&$`><") {
		return "", nil, ErrInvalid
	}
	if strings.EqualFold(osName, "windows") {
		winPath := strings.ReplaceAll(relPath, "/", `\`)
		return "cmd", []string{"/c", "dir", winPath}, nil
	}
	return "ls", []string{"-la", "--", relPath}, nil
}

func (w *Worker) execLocalReadFile(ctx context.Context, userID string, status localconnector.Status, lcCtx localConnectorTurnContext, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		DirectoryID string `json:"directoryId"`
		Path        string `json:"path"`
	}
	if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Path) == "" {
		return nil, ErrInvalid
	}
	wsID, relPath, err := resolveTargetWorkspaceAndRelPath(status, lcCtx, in.DirectoryID, in.Path, false)
	if err != nil {
		return nil, err
	}
	out, err := w.relayJSON(ctx, userID, "fs.read", map[string]string{"workspaceId": wsID, "path": relPath})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Content string `json:"content"`
	}
	if json.Unmarshal(out, &resp) != nil {
		return nil, ErrAgentServerUnavailable
	}
	return json.Marshal(map[string]any{"directoryId": wsID, "path": relPath, "content": truncateLocalOutput(resp.Content)})
}

func (w *Worker) execLocalSearchText(ctx context.Context, userID string, status localconnector.Status, lcCtx localConnectorTurnContext, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		DirectoryID string `json:"directoryId"`
		Query       string `json:"query"`
		MaxMatches  int    `json:"maxMatches"`
	}
	if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Query) == "" {
		return nil, ErrInvalid
	}
	wsID, _, err := resolveTargetWorkspaceAndRelPath(status, lcCtx, in.DirectoryID, ".", true)
	if err != nil {
		return nil, err
	}
	out, err := w.relayJSON(ctx, userID, "fs.search", map[string]any{"workspaceId": wsID, "query": in.Query, "maxMatches": in.MaxMatches})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Matches []json.RawMessage `json:"matches"`
	}
	if json.Unmarshal(out, &resp) != nil {
		return nil, ErrAgentServerUnavailable
	}
	if resp.Matches == nil {
		resp.Matches = []json.RawMessage{}
	}
	return json.Marshal(map[string]any{"directoryId": wsID, "matches": resp.Matches})
}

func (w *Worker) execLocalGit(ctx context.Context, userID string, status localconnector.Status, lcCtx localConnectorTurnContext, toolName string, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		DirectoryID string `json:"directoryId"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &in) != nil {
		return nil, ErrInvalid
	}
	wsID, _, err := resolveTargetWorkspaceAndRelPath(status, lcCtx, in.DirectoryID, ".", true)
	if err != nil {
		return nil, err
	}
	method := "git.status"
	if toolName == "local_connector_git_diff__v1" {
		method = "git.diff"
	}
	out, err := w.relayJSON(ctx, userID, method, map[string]string{"workspaceId": wsID})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Output string `json:"output"`
	}
	if json.Unmarshal(out, &resp) != nil {
		return nil, ErrAgentServerUnavailable
	}
	return json.Marshal(map[string]any{"directoryId": wsID, "output": truncateLocalOutput(resp.Output)})
}

func (w *Worker) execLocalWriteFile(ctx context.Context, userID string, turn Turn, status localconnector.Status, lcCtx localConnectorTurnContext, raw json.RawMessage) (json.RawMessage, error) {
	if turn.WorkMode == WorkModePlan {
		return nil, fmt.Errorf("当前处于计划只读模式，不允许写入本机文件: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	var in struct {
		DirectoryID string `json:"directoryId"`
		Path        string `json:"path"`
		Content     string `json:"content"`
	}
	if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Path) == "" {
		return nil, ErrInvalid
	}
	wsID, relPath, err := resolveTargetWorkspaceAndRelPath(status, lcCtx, in.DirectoryID, in.Path, false)
	if err != nil {
		return nil, err
	}
	out, err := w.relayJSON(ctx, userID, "fs.write", map[string]string{"workspaceId": wsID, "path": relPath, "content": in.Content})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Written bool `json:"written"`
	}
	if json.Unmarshal(out, &resp) != nil {
		return nil, ErrAgentServerUnavailable
	}
	return json.Marshal(map[string]any{"directoryId": wsID, "path": relPath, "written": resp.Written})
}

func (w *Worker) execLocalCommand(ctx context.Context, userID string, turn Turn, status localconnector.Status, lcCtx localConnectorTurnContext, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if turn.WorkMode == WorkModePlan {
		return nil, fmt.Errorf("当前处于计划只读模式，不允许在本机执行修改或命令: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	var in struct {
		DirectoryID string   `json:"directoryId"`
		Command     string   `json:"command"`
		Args        []string `json:"args"`
	}
	if json.Unmarshal(call.Arguments, &in) != nil || strings.TrimSpace(in.Command) == "" {
		return nil, ErrInvalid
	}
	wsID, _, err := resolveTargetWorkspaceAndRelPath(status, lcCtx, in.DirectoryID, ".", true)
	if err != nil {
		return nil, err
	}
	res, err := w.config.LocalConnector.ExecuteJob(ctx, localconnector.ExecuteJobRequest{
		UserID:         userID,
		WorkspaceID:    turn.WorkspaceID,
		ConversationID: turn.ConversationID,
		TurnID:         turn.ID,
		SourceCallID:   call.SourceCallID,
		DirectoryID:    wsID,
		Command:        in.Command,
		Args:           in.Args,
	})
	if err != nil {
		return nil, resolveLocalConnectorFailure(err)
	}
	return json.Marshal(map[string]any{
		"directoryId": wsID, "exitCode": res.ExitCode,
		"stdout": truncateLocalOutput(res.Stdout), "stderr": truncateLocalOutput(res.Stderr),
	})
}

type localExecResponse struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

func (w *Worker) relayExec(ctx context.Context, userID, wsID, command string, args []string) (localExecResponse, error) {
	out, err := w.relayJSON(ctx, userID, "proc.exec", map[string]any{"workspaceId": wsID, "command": command, "args": args})
	if err != nil {
		return localExecResponse{}, err
	}
	var res localExecResponse
	if json.Unmarshal(out, &res) != nil {
		return localExecResponse{}, ErrAgentServerUnavailable
	}
	return res, nil
}

func (w *Worker) relayJSON(ctx context.Context, userID, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, ErrInvalid
	}
	out, err := w.config.LocalConnector.RelayToolRPC(ctx, userID, method, raw)
	if err != nil {
		return nil, resolveLocalConnectorFailure(err)
	}
	return out, nil
}

func resolveTargetWorkspaceAndRelPath(status localconnector.Status, lcCtx localConnectorTurnContext, requestedWS, requestedPath string, allowDot bool) (string, string, error) {
	if len(status.DispatchedDirectories) == 0 {
		return "", "", fmt.Errorf("用户本机尚未授权并下发任何工程目录，请提示用户在左下角或开发机设置中点击选择本机目录: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	}
	dir, stripped, err := matchWorkspaceDir(status.DispatchedDirectories, lcCtx.targets, requestedWS, requestedPath)
	if err != nil {
		return "", "", err
	}
	rel, err := sanitizeRelativeWorkspacePath(stripped, allowDot)
	if err != nil {
		return "", "", err
	}
	return dir.ID, rel, nil
}
