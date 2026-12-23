package botchannel

import (
	"errors"
	"strings"
	"unicode"
)

// CanonicalCommand 统一指令名的空白、开头斜杠和大小写，供校验与业务分发共用。
func CanonicalCommand(command string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(command), "/"))
}

// Parse 只解析用户正文首字符的独立斜杠指令；引用、代码块及模型输出不会进入此入口。
func Parse(text string) (Input, error) {
	raw := strings.TrimLeftFunc(text, unicode.IsSpace)
	head := raw
	if index := strings.IndexFunc(raw, unicode.IsSpace); index >= 0 {
		head = raw[:index]
	}
	if strings.EqualFold(head, "/automation") {
		return parseAutomation(raw[len(head):], len(raw) > len(head))
	}
	text = strings.TrimSpace(text)
	input := Input{Text: text}
	if !strings.HasPrefix(text, "/") {
		return input, nil
	}
	head, rest := text, ""
	if index := strings.IndexFunc(text, unicode.IsSpace); index >= 0 {
		head, rest = text[:index], text[index:]
	}
	input.Command = CanonicalCommand(head)
	if strings.ContainsAny(text, "\r\n") {
		return input, errors.New("指令请单独发送一行；多行内容请作为普通消息发送。")
	}
	if input.Command == "" {
		return input, errors.New("请输入指令名称，例如 /help。")
	}
	for _, r := range input.Command {
		if r != '-' && (r < 'a' || r > 'z') {
			return input, errors.New("指令名称无效，输入 /help 查看指令。")
		}
	}
	var value strings.Builder
	var quote rune
	escaped, started := false, false
	flush := func() {
		if started {
			input.Args = append(input.Args, value.String())
			value.Reset()
			started = false
		}
	}
	for _, r := range rest {
		if escaped {
			value.WriteRune(r)
			escaped = false
			started = true
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				value.WriteRune(r)
			}
			started = true
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			started = true
			continue
		}
		if unicode.IsSpace(r) {
			flush()
			continue
		}
		value.WriteRune(r)
		started = true
	}
	if quote != 0 || escaped {
		return input, errors.New("指令参数中的引号或转义未闭合。")
	}
	flush()
	maximum := -1
	switch input.Command {
	case "assistant", "new", "clear", "cancel", "retry", "result", "context", "status":
		maximum = 0
	case "workspace", "dev-machine", "project", "conversations", "topic", "task", "automations", "skill-unload", "group-admin":
		maximum = 1
	case "skill-load", "run":
		maximum = 2
	case "draft":
		maximum = 3
	}
	if maximum >= 0 && len(input.Args) > maximum {
		if input.Command == "draft" {
			return input, errors.New("该指令参数过多；含空格的值请用引号包裹，例如 /draft title \"修复 登录\"。")
		}
		return input, errors.New("该指令参数过多，请输入 /help 查看用法。")
	}
	return input, nil
}
func KnownCommand(command string) bool {
	switch CanonicalCommand(command) {
	case "", "help", "login", "group-admin", "topic", "assistant", "workspace", "dev-machine", "task", "automation", "automations", "project", "new", "conversations", "context", "clear", "skill-list", "skill-load", "skill-unload", "status", "run", "draft", "cancel", "retry", "result":
		return true
	}
	return false
}

const HelpText = `平台助手（默认以本人身份操作授权平台资源）

/automation run <流程名称> [用户内容] — 以本人权限运行已发布流程
/automation <自然语言需求> — 查找并运行流程；重名时先选择
/workspace [ID] — 查看或选择 Workspace
/assistant — 返回平台助手
/dev-machine [ID] — 查看或进入本人的个人开发机
/project [ID] — 查看或选择 SkyBot Project
/task [TaskID|new] — 查看或选择任务；new 新建或恢复任务草稿
/draft [字段] [值或关键词] — 查看或填写 Task 草稿（title、kb、git、repo、branch、flow、version、input、model）
/automations [RunID] — 查看或选择自动化运行；/status、/result 查看状态和结果
/status — 查看当前模式、目标与执行状态
/context — 查看当前模式、资源与上下文
/new — 开始新会话
/conversations [ID] — 查看或恢复 SkyBot 会话
/clear — 清理当前上下文（保留历史记录）
/skill-list — 列出可用 Skill
/skill-load <ID> <精确版本> — 为当前会话加载 Skill
/skill-unload <ID> — 卸载 Skill
/run — 校验 Task 草稿并展示确认摘要；/run confirm <修订号> 确认创建
/cancel、/retry、/result — 管理当前执行
/topic on|off|status — 设置 IM 回复话题模式（修改限平台管理员）
/group-admin <平台用户ID> — 在群内将管理权交给当前可写的平台成员（仅现任群管理员）
/login — 账号绑定说明
/help — 查看指令

群聊可 @Bot 发起流程；其他个人资源指令请移至私聊。引用文字、代码和附件不会作为指令执行。`

// parseAutomation 只拆出动作，正文不经过引号解析，保留内部空白和多行。
func parseAutomation(rest string, present bool) (Input, error) {
	input := Input{Command: "automation"}
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	if !present || strings.TrimSpace(rest) == "" {
		return input, errors.New("用法：/automation run <流程名称> [用户内容]，或 /automation <自然语言需求>。")
	}
	index := strings.IndexFunc(rest, unicode.IsSpace)
	if index < 0 {
		if rest == "run" {
			return input, errors.New("请填写要运行的流程名称。")
		}
		input.Text = rest
		return input, nil
	}
	command, body := rest[:index], strings.TrimLeftFunc(rest[index:], unicode.IsSpace)
	if command == "run" && strings.TrimSpace(body) == "" {
		return input, errors.New("请填写要运行的流程名称。")
	}
	input.Args = []string{command}
	input.Text = body
	return input, nil
}
