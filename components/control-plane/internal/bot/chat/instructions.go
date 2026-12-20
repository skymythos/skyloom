package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

type InstructionSnapshot = api.InstructionSnapshot
type InstructionSource = api.InstructionSource

// InstructionResolver 只解析当前主体有权使用的配置；依赖失败不伪装成未配置。
// 返回的来源在 Turn 准入复制并持久化，Worker 不再次读取当前设置。
type InstructionResolver interface {
	ResolveInstructions(context.Context, iam.Principal, string, ConversationType) ([]InstructionSource, error)
}

func (a *Application) SetInstructionResolver(resolver InstructionResolver) error {
	if a == nil || resolver == nil {
		return ErrInvalid
	}
	a.instructions = resolver
	return nil
}

func (a *Application) freezeInstructions(ctx context.Context, principal iam.Principal, workspaceID, projectID, conversationID string, kind ConversationType) (*InstructionSnapshot, error) {
	if a.instructions == nil && a.groupMemories == nil && a.installedCapabilities == nil {
		return nil, nil
	}
	var sources []InstructionSource
	var err error
	if a.instructions != nil {
		sources, err = a.instructions.ResolveInstructions(ctx, principal, workspaceID, kind)
	}
	if err != nil {
		return nil, err
	}
	sources, err = freezeSharedGroupInstructions(ctx, principal, workspaceID, sources)
	if err != nil {
		return nil, err
	}
	sources, err = a.freezeGroupMemories(ctx, principal, sources)
	if err != nil {
		return nil, err
	}
	// 项目路径只用于本人执行定位，私有项目指令不能自动变成群讨论上下文。
	_, shared := sharedGroupContext(ctx)
	if projectID != "" && !shared {
		project, err := a.instructionProject(ctx, principal, workspaceID, projectID, conversationID)
		if err != nil {
			return nil, err
		}
		sources = append(sources, InstructionSource{Kind: "project", ID: project.ID, Name: project.Name, Version: fmt.Sprint(project.Revision), Content: project.Instructions, Enabled: strings.TrimSpace(project.Instructions) != ""})
	}
	if !shared && kind == ConversationTypeAgentSession && a.installedCapabilities != nil {
		if installed, capErr := a.installedCapabilities.ResolveActiveCapabilities(ctx, principal, workspaceID, "turn-freeze"); capErr == nil {
			sources = append(sources, installedInstructionSources(installed)...)
		}
	}
	if len(sources) == 0 && a.instructions == nil && a.groupMemories == nil {
		return nil, nil
	}
	return cloneInstructions(&InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: sources}), nil
}

func freezeSharedGroupInstructions(ctx context.Context, principal iam.Principal, workspace string, sources []InstructionSource) ([]InstructionSource, error) {
	group, shared := sharedGroupContext(ctx)
	if !shared {
		return sources, nil
	}
	if group.OwnerID != principal.SubjectID || group.WorkspaceID != workspace {
		return nil, ErrForbidden
	}
	public := make([]InstructionSource, 0, len(sources)+2)
	for _, source := range sources {
		switch source.Kind {
		case "platform", "system_skill", "employee_identity", "group_employee_experience":
			public = append(public, source)
		}
	}
	frozen, err := groupInstruction(group)
	if err != nil {
		return nil, err
	}
	public = append(public, frozen, InstructionSource{Kind: "group_context_binding", ID: group.Snapshot.GroupChatID, Name: "共享群身份", Version: group.Snapshot.TopicID, Digest: group.Snapshot.Digest, Content: group.Snapshot.SnapshotID, Enabled: true})
	return public, nil
}

// PreviewInstructions 仅解析已保存配置，不创建 Turn；会话与项目必须属于当前用户和 Workspace。
func (a *Application) PreviewInstructions(ctx context.Context, principal iam.Principal, workspaceID, conversationID, projectID string) (*InstructionSnapshot, error) {
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	kind := ConversationTypeAgentSession
	if conversationID != "" {
		binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, conversationID)
		if err != nil {
			return nil, err
		}
		if binding.WorkspaceID != workspaceID {
			return nil, ErrForbidden
		}
		if projectID != "" && projectID != binding.ProjectID {
			return nil, ErrInvalid
		}
		projectID, kind = binding.ProjectID, binding.Type
	}
	snapshot, err := a.freezeInstructions(ctx, principal, workspaceID, projectID, conversationID, kind)
	if err == nil && snapshot == nil {
		return nil, ErrCapabilityUnavailable
	}
	return snapshot, err
}

func cloneInstructions(value *InstructionSnapshot) *InstructionSnapshot {
	if value == nil {
		return nil
	}
	result := *value
	result.Sources = append([]InstructionSource(nil), value.Sources...)
	for i := range result.Sources {
		result.Sources[i].Files = cloneInstructionFiles(value.Sources[i].Files)
	}
	return &result
}

func instructionsJSON(value *InstructionSnapshot) []byte {
	encoded, _ := json.Marshal(value)
	return encoded
}

// instructionPrompt 只注入已启用来源，完整 Skill 文件通过本轮只读工具按需读取。
// 明确保留用户/项目来源，个人设置不能扩张平台权限或工具能力。
func instructionPrompt(value *InstructionSnapshot) string {
	if value == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 本轮冻结指令\n以下规则保留各自来源。本轮快照替代历史轮次的个人与项目设置。平台权限边界始终适用；项目明确约定优先于个人通用习惯。Skill 不安装或授予工具，缺失能力须如实说明。\n")
	for _, source := range value.Sources {
		if !source.Enabled {
			continue
		}
		fmt.Fprintf(&b, "\n### %s · %s · %s\n%s\n", source.Kind, source.Name, source.Version, source.Content)
		if isFrozenSkillSource(source) {
			fmt.Fprintf(&b, "适用时先调用 system_skill_read__v1，skillId=%q，path=SKILL.md；需要其他包内文件时使用同一工具读取。\n", source.ID)
		}
	}
	return b.String()
}

// frozenSkillTools 只读取本轮已授权且冻结的包；模型不能通过路径越界或指定其他 Turn 获取内容。
func frozenSkillTools(turn Turn) ([]agentruntime.RuntimeTool, error) {
	snapshot := cloneInstructions(turn.Instructions)
	if !hasSystemSkill(snapshot) {
		return nil, nil
	}
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: "system_skill_read", Version: "v1", Description: sessiontools.SkillReadDescription, InputSchema: json.RawMessage(sessiontools.SkillReadInputSchema), OutputSchema: json.RawMessage(sessiontools.SkillReadOutputSchema), Timeout: 5 * time.Second, MaxOutputBytes: 128 << 10}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if call.TurnID != turn.ID || call.WorkspaceID != turn.WorkspaceID || call.Name != definition.ProviderName() {
			return nil, ErrForbidden
		}
		var input frozenSkillRead
		if json.Unmarshal(call.Arguments, &input) != nil || input.Offset < 0 {
			return nil, ErrInvalid
		}
		for _, source := range snapshot.Sources {
			if isFrozenSkillSource(source) && source.Enabled && source.ID == input.SkillID {
				return readFrozenSkillSource(source, input)
			}
		}
		return nil, ErrNotFound
	}))
}

type frozenSkillRead = sessiontools.SkillRead

func readFrozenSkillSource(source InstructionSource, input frozenSkillRead) (json.RawMessage, error) {
	if len(source.Files) == 0 && source.Kind == "system_skill" && source.ID == systemskills.PlatformDocsSkillID {
		return readEmbeddedPlatformDocsSource(source, input)
	}
	return marshalFrozenSkillRead(source, input)
}

func readEmbeddedPlatformDocsSource(source InstructionSource, input frozenSkillRead) (json.RawMessage, error) {
	meta := systemskills.PlatformDocsMeta()
	hydrated := api.InstructionSource{Kind: source.Kind, ID: source.ID, Name: source.Name, Version: source.Version, Digest: source.Digest, Enabled: source.Enabled}
	if hydrated.Version == "" {
		hydrated.Version = meta.Version
	}
	if hydrated.Digest == "" {
		hydrated.Digest = meta.Digest
	}
	if input.Path == "" {
		for _, docPath := range systemskills.PlatformDocsPaths() {
			hydrated.Files = append(hydrated.Files, api.InstructionFile{Path: docPath})
		}
	} else {
		file, ok := systemskills.PlatformDocsFile(input.Path)
		if !ok {
			return nil, ErrNotFound
		}
		hydrated.Files = []api.InstructionFile{{Path: file.Path, Content: file.Content, Executable: file.Executable}}
	}
	return marshalFrozenSkillRead(hydrated, input)
}

func marshalFrozenSkillRead(source InstructionSource, input frozenSkillRead) (json.RawMessage, error) {
	result, err := sessiontools.ReadFrozenSkillSource(source, input)
	switch {
	case errors.Is(err, sessiontools.ErrInvalid):
		return nil, ErrInvalid
	case errors.Is(err, sessiontools.ErrNotFound):
		return nil, ErrNotFound
	default:
		return result, err
	}
}

func isFrozenSkillSource(source InstructionSource) bool {
	return source.Kind == "system_skill" || source.Kind == "selected_skill" || source.Kind == "installed_skill"
}

func hasSystemSkill(snapshot *InstructionSnapshot) bool {
	if snapshot != nil {
		for _, source := range snapshot.Sources {
			if isFrozenSkillSource(source) && source.Enabled {
				return true
			}
		}
	}
	return false
}

type memoryQueryKey struct{}

func WithMemoryQuery(ctx context.Context, query string) context.Context {
	return context.WithValue(ctx, memoryQueryKey{}, query)
}
func MemoryQuery(ctx context.Context) string {
	value, _ := ctx.Value(memoryQueryKey{}).(string)
	return value
}
