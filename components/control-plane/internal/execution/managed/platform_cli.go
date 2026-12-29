package managed

import (
	"bytes"
	"context"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func stagePlatformCLIAccess(access *PlatformCLIAccess, envs map[string]string) {
	if access == nil {
		return
	}
	endpoint := strings.TrimSpace(access.Endpoint)
	token := strings.TrimSpace(access.Token)
	if endpoint == "" || token == "" {
		return
	}
	envs["SKYMYTHOS_CLI_ENDPOINT"] = endpoint
	envs["SKYMYTHOS_CLI_TOKEN"] = token
}

func stageManagedSystemSkills(
	ctx context.Context,
	opts RemoteACPOptions,
	configDir string,
	envs map[string]string,
) error {
	if opts.Client == nil || strings.TrimSpace(configDir) == "" {
		return nil
	}
	runtimeID := firstNonEmpty(opts.Node.RuntimeID, opts.Node.Model.RuntimeID)
	def, ok := agentruntime.Get(runtimeID)
	if !ok {
		return nil
	}
	if opts.domain == DomainSession {
		if err := writeSessionModelInstructionFile(ctx, opts, configDir, runtimeID, def.InstructionFile); err != nil {
			return err
		}
		if def.HomeEnv != "" && strings.TrimSpace(envs[def.HomeEnv]) == "" {
			envs[def.HomeEnv] = configDir
		}
		return nil
	}
	if err := writeManagedSkillBundles(ctx, opts, configDir); err != nil {
		return err
	}
	if err := writeManagedInstructionFile(ctx, opts, configDir, runtimeID, def.InstructionFile); err != nil {
		return err
	}
	if def.HomeEnv != "" && strings.TrimSpace(envs[def.HomeEnv]) == "" {
		envs[def.HomeEnv] = configDir
	}
	return nil
}

func writeManagedSkillBundles(ctx context.Context, opts RemoteACPOptions, configDir string) error {
	for _, bundle := range systemskills.DefaultBundles() {
		for _, file := range bundle.Files {
			dest := path.Join(configDir, "skills", bundle.Name, file.Path)
			if err := opts.Client.WriteFile(ctx, opts.Target, dest, "", bytes.NewReader(file.Content)); err != nil {
				return err
			}
		}
	}
	return nil
}

const sessionZeroToolDiscipline = "当用户仅询问是否支持某项能力（如“你能帮我创建一个定时任务吗？”）或缺少必要业务参数时，必须以 0 次工具调用直接简明回答能否支持并追问所缺信息，严禁在此阶段预读无关 Skill、枚举资源列表或运行命令探测工作区。"

func composeSessionRuntimeInstructions(node NodeSpec) string {
	var sections []string
	if base := strings.TrimSpace(node.Model.Instructions); base != "" {
		sections = append(sections, base)
	}
	var skillLines []string
	if node.Materialize != nil {
		for _, pkg := range node.Materialize.Packages {
			name := strings.TrimSpace(pkg.Name)
			if name == "" || strings.EqualFold(strings.TrimSpace(pkg.Kind), "cli") {
				continue
			}
			skillLines = append(skillLines, "- "+name+": .agents/skills/"+name+"/SKILL.md")
		}
	}
	if len(sections) == 0 && len(skillLines) == 0 {
		return ""
	}
	sections = append(sections, sessionZeroToolDiscipline)
	if len(skillLines) > 0 {
		sections = append(sections, "已挂载业务 Skill 确切路径（仅在用户请求命中对应业务时按以下相对路径读取，包内脚本已具备可执行权限可直接调用）：\n"+strings.Join(skillLines, "\n"))
	}
	return strings.Join(sections, "\n\n")
}

func writeSessionModelInstructionFile(ctx context.Context, opts RemoteACPOptions, configDir, runtimeID, instructionFile string) error {
	if instructionFile == "" || runtimeID == "codex" {
		return nil
	}
	body := composeSessionRuntimeInstructions(opts.Node)
	if body == "" {
		return nil
	}
	return opts.Client.WriteFile(ctx, opts.Target, path.Join(configDir, instructionFile), "", strings.NewReader(body+"\n"))
}

func writeManagedInstructionFile(ctx context.Context, opts RemoteACPOptions, configDir, runtimeID, instructionFile string) error {
	if instructionFile == "" {
		return nil
	}
	body := systemskills.Instructions
	if runtimeID != "codex" {
		if custom := strings.TrimSpace(opts.Node.Model.Instructions); custom != "" {
			body = custom + "\n\n" + body
		}
	}
	return opts.Client.WriteFile(ctx, opts.Target, path.Join(configDir, instructionFile), "", strings.NewReader(body))
}
