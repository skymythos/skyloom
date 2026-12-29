package schedule

import (
	"fmt"
	"strings"
	"time"
)

const (
	schedulePromptHintWeb = "\n当用户仅询问能否创建定时任务（如“你能帮我创建一个定时任务吗？”）或尚未提供具体任务内容与执行时间/频率时，必须以 0 次工具调用直接简明回答可以创建，并询问任务内容、执行时间和频率；严禁在此阶段调用 `skybot_schedule__v1`（包括 `list` 或空草稿）、预读无关 Skill 或探索工作区文件。当用户已明确给出创建/修改内容与时间意图，或明确要求查看、暂停、恢复、立即运行、删除定时任务/提醒/周期监控时，请直接调用 `skybot_schedule__v1` 工具完成操作，不要要求用户手动配置 Cron 表达式。注意：`create` 与 `update` 会生成待确认草稿并向前端弹出预填表单，用户点保存后才真正生效，在用户确认保存前不要宣称任务已创建或已修改，只需简明告知草稿内容并引导确认。需要停止某个已完成目标的监控任务时，使用 `mode=\"complete\"` 并写明原因。\n"
	schedulePromptHintIM  = "\n当用户仅询问能否创建定时任务（如“你能帮我创建一个定时任务吗？”）或尚未提供具体任务内容与执行时间/频率时，必须以 0 次工具调用直接简明回答可以创建，并询问任务内容、执行时间和频率；严禁在此阶段调用 `skybot_schedule__v1`（包括 `list` 或空草稿）、预读无关 Skill 或探索工作区文件。当用户已明确给出创建/修改内容与时间意图，或明确要求查看、暂停、恢复、立即运行、删除定时任务/提醒/周期监控时，请直接调用 `skybot_schedule__v1` 工具完成操作，不要要求用户手动配置 Cron 表达式。注意：当前在 IM 对话中，`create` 与 `update` 会直接向用户推送交互确认卡片，用户点击确认后即刻保存生效（无需去 Web 端打开弹窗）；在用户点击确认前不要宣称任务已创建或已修改，如果用户取消则如实说明已取消。定时任务后续在云端运行时，有重要发现或失败会主动通过平台 IM 私聊通知用户。需要停止某个已完成目标的监控任务时，使用 `mode=\"complete\"` 并写明原因。\n"
	confirmPromptRunes    = 160
)

// PromptHint 根据调用是否来自 IM 渠道返回对应的定时任务工具提示词。
func PromptHint(fromIMChannel bool) string {
	if fromIMChannel {
		return schedulePromptHintIM
	}
	return schedulePromptHintWeb
}

// FormatConfirmSummary 生成 IM 渠道创建或修改定时任务时的交互卡片确认摘要。
func FormatConfirmSummary(operation, name, kind, cronExpr string, runAt, untilAt *time.Time, timezone, sessionMode, prompt string) string {
	actionLabel := "创建定时任务"
	if operation == "update" {
		actionLabel = "修改定时任务"
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	triggerDesc := formatConfirmTrigger(kind, cronExpr, runAt, untilAt, loc)
	sessionDesc := "在当前会话线程续跑"
	if sessionMode == "fresh" {
		sessionDesc = "每次新建独立会话"
	}
	preview := compactPromptPreview(prompt, confirmPromptRunes)
	return fmt.Sprintf("%s「%s」\n触发规则：%s（时区：%s）\n会话模式：%s\n执行内容：%s",
		actionLabel, name, triggerDesc, timezone, sessionDesc, preview)
}

func formatConfirmTrigger(kind, cronExpr string, runAt, untilAt *time.Time, loc *time.Location) string {
	if kind == "once" && runAt != nil {
		return "单次执行 · " + runAt.In(loc).Format("2006-01-02 15:04:05 MST")
	}
	desc := "周期执行（Cron: " + cronExpr + "）"
	if untilAt != nil {
		desc += "，截止 " + untilAt.In(loc).Format("2006-01-02 15:04")
	}
	return desc
}

func compactPromptPreview(prompt string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(prompt)), " ")
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	return string(runes[:maxRunes]) + "..."
}
