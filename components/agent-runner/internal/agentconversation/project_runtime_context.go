package agentconversation

import (
	"strconv"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// projectIdentityContext 将已绑定项目的名称与规范目录一起投影为参考事实。
// 字段加引号并限制输出大小，避免名称中的换行改变结构或挤占说明和记忆预算。
func projectIdentityContext(project api.Project) string {
	if project.ID == "" {
		return ""
	}
	var identity strings.Builder
	identity.WriteString("\n项目绑定（参考事实；项目名称/别名不要求与仓库目录名相同）：")
	for _, field := range []struct {
		label, value string
		budget       int
	}{
		{"项目 ID", project.ID, 1 << 10},
		{"项目名称/别名", project.Name, 1 << 10},
		{"项目根目录", project.RootPath, 4 << 10},
	} {
		identity.WriteString("\n" + field.label + "：" + truncateProjectContext(strconv.Quote(field.value), field.budget))
	}
	return identity.String()
}

func truncateProjectContext(value string, budget int) string {
	if len(value) <= budget {
		return value
	}
	marker := "…[已截断]"
	limit := budget - len(marker)
	if limit <= 0 {
		return marker[:budget]
	}
	end := 0
	for index := range value {
		if index > limit {
			break
		}
		end = index
	}
	return value[:end] + marker
}
