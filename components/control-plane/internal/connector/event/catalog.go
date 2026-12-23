package connevent

// Field 描述归一化事件 data 中的一个扁平字段。触发器参数映射按字段名取值，
// 因此 name 就是 data 的键名；类型限定为 string、number、boolean 三种叶子。
type Field struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// EventType 描述一个可订阅的事件类型及其 data 字段。类型是精确匹配的，
// 所以带 action 的 provider 事件按 action 逐个列出（如 github.pull_request.opened）。
type EventType struct {
	Type        string  `json:"type"`
	Description string  `json:"description"`
	Fields      []Field `json:"fields"`
}

// ProviderCatalog 是一个 provider 的静态事件目录。
type ProviderCatalog struct {
	Provider string      `json:"provider"`
	Events   []EventType `json:"events"`
}

// Catalog 返回全部事件来源的静态目录（GitHub/Linear/Jira）。目录是 Console
// 渲染事件选择器与参数映射的唯一来源，因此字段名必须与事件入站产出的 data 键
// 保持一致。它不依赖数据库或请求身份，可以安全地作为只读 API 的数据源。
func Catalog() []ProviderCatalog {
	return []ProviderCatalog{
		{Provider: githubName, Events: githubEventCatalog()},
		{Provider: linearName, Events: linearEventCatalog()},
		{Provider: jiraName, Events: jiraEventCatalog()},
	}
}

// githubEventFamily 是一组共享 data 字段的事件，GitHub 用 event 头区分 family，
// 用 payload.action 区分具体类型。push 没有 action，只有 family 级类型。
type githubEventFamily struct {
	event       string
	description string
	actions     []string
	fields      []Field
}

// githubEventFamilies 是受支持的 GitHub 事件。actions 来自 GitHub webhook 文档的
// 事件 action 列表；新增 action 时同步补充，否则该 action 的投递仍会入队，
// 但 Console 无法从目录中选到它。
var githubEventFamilies = []githubEventFamily{
	{
		event:       "push",
		description: "向仓库推送分支或标签。type 固定为 github.push，不含 action。",
		fields: githubFields(false,
			Field{Name: "ref", Type: "string", Description: "完整引用名，如 refs/heads/main。"},
			Field{Name: "branch", Type: "string", Description: "分支名；ref 不是 refs/heads/ 时省略。"},
			Field{Name: "before", Type: "string", Description: "推送前的提交 SHA。"},
			Field{Name: "after", Type: "string", Description: "推送后的提交 SHA。"},
			Field{Name: "commit_count", Type: "number", Description: "本次投递包含的提交数。"},
			Field{Name: "head_commit_message", Type: "string", Description: "最新提交信息，截断到 1KiB。"},
			Field{Name: "pusher", Type: "string", Description: "执行推送的用户名（payload.pusher.name）。"},
			Field{Name: "compare_url", Type: "string", Description: "提交对比页面地址。"},
		),
	},
	{
		event:       "pull_request",
		description: "Pull request 的创建、更新、评审等动作，带 action 后缀。",
		actions:     []string{"assigned", "auto_merge_disabled", "auto_merge_enabled", "closed", "converted_to_draft", "demilestoned", "dequeued", "edited", "enqueued", "labeled", "locked", "milestoned", "opened", "ready_for_review", "reopened", "review_request_removed", "review_requested", "stacked", "synchronize", "unassigned", "unlabeled", "unlocked"},
		fields: githubFields(true,
			Field{Name: "number", Type: "number", Description: "Pull request 编号。"},
			Field{Name: "title", Type: "string", Description: "标题，截断到 1KiB。"},
			Field{Name: "url", Type: "string", Description: "Pull request 页面地址（html_url）。"},
			Field{Name: "state", Type: "string", Description: "open 或 closed。"},
			Field{Name: "base_branch", Type: "string", Description: "目标分支名。"},
			Field{Name: "head_branch", Type: "string", Description: "来源分支名。"},
			Field{Name: "head_sha", Type: "string", Description: "来源分支最新提交 SHA。"},
			Field{Name: "author", Type: "string", Description: "PR 作者的 login。"},
			Field{Name: "draft", Type: "boolean", Description: "是否为草稿。"},
			Field{Name: "labels_json", Type: "string", Description: "完整标签数组的 JSON，用于精确过滤。"},
			Field{Name: "labels", Type: "string", Description: "标签名以 \", \" 连接。"},
			Field{Name: "body", Type: "string", Description: "正文，截断到 8KiB。"},
		),
	},
	{
		event:       "issues",
		description: "Issue 的创建、编辑、状态与标签等动作，带 action 后缀。",
		actions:     []string{"assigned", "closed", "deleted", "demilestoned", "edited", "field_added", "field_removed", "labeled", "locked", "milestoned", "opened", "pinned", "reopened", "transferred", "typed", "unassigned", "unlabeled", "unlocked", "unpinned", "untyped"},
		fields: githubFields(true,
			Field{Name: "number", Type: "number", Description: "Issue 编号。"},
			Field{Name: "title", Type: "string", Description: "标题，截断到 1KiB。"},
			Field{Name: "url", Type: "string", Description: "Issue 页面地址（html_url）。"},
			Field{Name: "state", Type: "string", Description: "open 或 closed。"},
			Field{Name: "author", Type: "string", Description: "Issue 作者的 login。"},
			Field{Name: "labels_json", Type: "string", Description: "完整标签数组的 JSON，用于精确过滤。"},
			Field{Name: "labels", Type: "string", Description: "标签名以 \", \" 连接。"},
			Field{Name: "body", Type: "string", Description: "正文，截断到 8KiB。"},
		),
	},
	{
		event:       "issue_comment",
		description: "Issue 或 Pull request 评论的创建、编辑与删除，带 action 后缀。",
		actions:     []string{"created", "deleted", "edited", "pinned", "unpinned"},
		fields: githubFields(true,
			Field{Name: "number", Type: "number", Description: "所属 Issue 或 Pull request 编号。"},
			Field{Name: "issue_title", Type: "string", Description: "所属 Issue 标题，截断到 1KiB。"},
			Field{Name: "comment_body", Type: "string", Description: "评论正文，截断到 8KiB。"},
			Field{Name: "comment_url", Type: "string", Description: "评论页面地址（comment.html_url）。"},
			Field{Name: "author", Type: "string", Description: "评论作者的 login。"},
		),
	},
	{
		event:       "workflow_run",
		description: "GitHub Actions 工作流运行的状态变化，带 action 后缀。",
		actions:     []string{"completed", "in_progress", "requested"},
		fields: githubFields(true,
			Field{Name: "workflow_name", Type: "string", Description: "工作流名称。"},
			Field{Name: "conclusion", Type: "string", Description: "运行结论，如 success、failure；运行中为空。"},
			Field{Name: "status", Type: "string", Description: "运行状态，如 queued、in_progress、completed。"},
			Field{Name: "run_url", Type: "string", Description: "运行页面地址（html_url）。"},
			Field{Name: "head_branch", Type: "string", Description: "运行所处的分支名。"},
			Field{Name: "head_sha", Type: "string", Description: "运行所处的提交 SHA。"},
			Field{Name: "event", Type: "string", Description: "触发运行的事件名，如 push。"},
		),
	},
	{
		event:       "release",
		description: "Release 的创建、发布与编辑，带 action 后缀。",
		actions:     []string{"created", "deleted", "edited", "prereleased", "published", "released", "unpublished"},
		fields: githubFields(true,
			Field{Name: "tag_name", Type: "string", Description: "Release 标签名。"},
			Field{Name: "name", Type: "string", Description: "Release 名称。"},
			Field{Name: "url", Type: "string", Description: "Release 页面地址（html_url）。"},
			Field{Name: "draft", Type: "boolean", Description: "是否为草稿。"},
			Field{Name: "prerelease", Type: "boolean", Description: "是否为预发布。"},
			Field{Name: "author", Type: "string", Description: "发布者的 login。"},
			Field{Name: "body", Type: "string", Description: "发布说明，截断到 8KiB。"},
		),
	},
	{
		event:       "pull_request_review",
		description: "Pull request 评审的提交、编辑与撤销，带 action 后缀。",
		actions:     []string{"dismissed", "edited", "submitted"},
		fields: githubFields(true,
			Field{Name: "number", Type: "number", Description: "被评审的 Pull request 编号。"},
			Field{Name: "title", Type: "string", Description: "Pull request 标题，截断到 1KiB。"},
			Field{Name: "url", Type: "string", Description: "Pull request 页面地址。"},
			Field{Name: "state", Type: "string", Description: "评审结论，如 approved、changes_requested、commented。"},
			Field{Name: "review_body", Type: "string", Description: "评审正文，截断到 8KiB。"},
			Field{Name: "review_url", Type: "string", Description: "评审页面地址（review.html_url）。"},
			Field{Name: "author", Type: "string", Description: "评审人的 login。"},
		),
	},
	{
		event:       "check_run",
		description: "Check run 的创建与完成，带 action 后缀。",
		actions:     []string{"completed", "created", "requested_action", "rerequested"},
		fields: githubFields(true,
			Field{Name: "check_name", Type: "string", Description: "Check run 名称。"},
			Field{Name: "status", Type: "string", Description: "Check run 状态。"},
			Field{Name: "conclusion", Type: "string", Description: "完成结论，如 success、failure。"},
			Field{Name: "url", Type: "string", Description: "Check run 页面地址（html_url）。"},
			Field{Name: "head_sha", Type: "string", Description: "Check run 对应的提交 SHA。"},
			Field{Name: "branch", Type: "string", Description: "Check suite 的分支名。"},
		),
	},
}

// githubEventCatalog 把 family 展开成精确事件类型列表：带 action 的 family 每个
// action 一条，push 这类无 action 的 family 只保留 family 级类型。
func githubEventCatalog() []EventType {
	var events []EventType
	for _, family := range githubEventFamilies {
		if len(family.actions) == 0 {
			events = append(events, EventType{Type: "github." + family.event, Description: family.description, Fields: cloneFields(family.fields)})
			continue
		}
		for _, action := range family.actions {
			events = append(events, EventType{Type: "github." + family.event + "." + action, Description: family.description, Fields: cloneFields(family.fields)})
		}
	}
	return events
}

// githubFields 返回一个 family 的完整字段描述：provider 通用字段在前，family 自己的
// 字段在后。push 没有 action，所以 includeAction 为 false。
func githubFields(includeAction bool, extra ...Field) []Field {
	fields := make([]Field, 0, len(extra)+3)
	if includeAction {
		fields = append(fields, Field{Name: "action", Type: "string", Description: "GitHub action，如 opened、created。"})
	}
	fields = append(fields,
		Field{Name: "repository", Type: "string", Description: "仓库 full_name（owner/repo），与订阅的 subject 一致。"},
		Field{Name: "sender", Type: "string", Description: "投递触发者的 login；没有真实用户时可能是 ghost。"},
	)
	return append(fields, extra...)
}

// cloneFields 复制字段切片，避免目录调用方修改共享的 family 定义。
func cloneFields(fields []Field) []Field {
	return append([]Field(nil), fields...)
}
