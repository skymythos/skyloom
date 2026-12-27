package identityhttp

import "strings"

// RequirementSource 是创建任务时可选择的需求来源。BuiltIn 为 true 的来源在每个部署中都
// 存在；其余来源由部署配置（lark/feishu/slack）或 tracker Connector 目录（linear/jira）
// 提供，所以同一来源可能既出现在配置里又出现在目录里，返回前必须去重。
type RequirementSource struct {
	ID      string `json:"id"`
	BuiltIn bool   `json:"builtIn"`
}

// supportedRequirementSources 是需求来源列表允许出现的 id：内置来源由函数直接写入，
// 其余是环境变量白名单的协作平台和 tracker Connector 目录动态提供的 provider。
// 过滤集中在这里，未知 provider 不会被回显给客户端。
var supportedRequirementSources = map[string]bool{
	"lark": true, "feishu": true, "slack": true, "dingtalk": true, "wecom": true, "linear": true, "jira": true,
}

// AvailableRequirementSources 返回内置来源加上可选来源，按输入顺序去重；id 会去掉首尾
// 空白并转小写。BuiltIn 只对 markdown 与 git-issue 为 true，其余来源都是可选来源。
//
// input → output（示例）：
//
//	([lark, lark, unsupported, linear]) → [markdown(builtIn) git-issue(builtIn) lark linear]
//	(nil) → [markdown(builtIn) git-issue(builtIn)]
func AvailableRequirementSources(optional []string) []RequirementSource {
	sources := []RequirementSource{{ID: "markdown", BuiltIn: true}, {ID: "git-issue", BuiltIn: true}}
	seen := map[string]bool{"markdown": true, "git-issue": true}
	for _, raw := range optional {
		id := strings.ToLower(strings.TrimSpace(raw))
		if !supportedRequirementSources[id] || seen[id] {
			continue
		}
		sources = append(sources, RequirementSource{ID: id})
		seen[id] = true
	}
	return sources
}
