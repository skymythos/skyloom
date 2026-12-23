# Harness 使用指南

> 在 SkyBot 中发起任务，配置数字员工和知识库，在收件箱跟进审批与交付。

> 官方文档：https://skymythos.ai/zh/docs/

SkyMythos Harness 由 Skyloom 提供支持。社区版可[自行部署](zh/enterprise-reference/licensing-and-support.md)，企业版包含社区版的全部功能，并提供私有化部署与定制服务。

左侧目录中的“企业版”表示主要操作需要企业版，“含企业版”表示只有部分功能需要企业版。正文会在对应功能旁标出 <Enterprise />，点击标记即可对比两个版本。

## 核心能力

- [SkyBot 与项目](zh/features/projects.md)：开展对话，围绕共享上下文持续协作。
- [研发任务](zh/features/engineering-suite/tasks.md)：围绕仓库和需求组织工程工作。
- [Autopilot](zh/features/autopilot-suite/autopilot.md)：管理托管智能体、会话与自动化。
- [数字员工](zh/features/employees.md)与[知识库](zh/features/knowledge-suite/knowledge.md)：管理可复用的专业能力和资料。
- [连接器](zh/features/connectors.md)与[云电脑](zh/features/dev-environments.md)：配置工具连接和执行环境。
- [Harness OpenAPI](zh/openapi/index.md) 提供接口规范和示例，方便业务系统调用智能体、触发流程和检索知识。

## 适用场景

| 场景类别 | 可以用 SkyMythos 做什么 | 推荐起点 |
| --- | --- | --- |
| 日常办公与职能协作 | 撰写与校对制度文书、归因客户反馈、起草合规核对清单、生成经营分析简报 | [创建任务](zh/getting-started/create-task.md) / [SkyBot 项目](zh/features/projects.md) |
| 代码开发与工程交付 | 阅读代码仓库、实现限定功能需求、补全单元测试、开展审查并交付 Git Diff | [研发任务（Tasks）](zh/features/engineering-suite/tasks.md) / [云电脑与本机连接器](zh/features/dev-environments.md) |
| 长期项目协同 | 围绕同一业务或技术专项持续补充资料、共享项目目录与积累项目记忆 | [项目（Projects）](zh/features/projects.md) |
| Autopilot 托管与自动化 | 发布 7×24 云端 Managed Agents（含多轮有状态 Sessions 与 MCP 审批门禁），或编排定时/事件自动化流程 | [Autopilot 与托管智能体](zh/features/autopilot-suite/autopilot.md) / [Managed Agent Sessions](zh/features/autopilot-suite/managed-sessions.md) |
| 专业数字员工任务 | 召唤已配置的岗位数字员工（HR、财务、法务、研发等），复用标准工作方法 | [数字员工（专家）](zh/features/employees.md) |
| 外部服务与 IM 协同 | 通过连接器对接 Git 仓库、飞书 / Lark、Slack、企业微信、钉钉与受控 MCP 服务执行工作 | [连接器](zh/features/connectors.md) / [IM 渠道接入](zh/im-integration/index.md) |
| 企业资料与知识复利 | 集中维护团队知识库、控制版本发布与权限范围，让每次结论都能回到原文 | [企业知识库](zh/features/knowledge-suite/knowledge.md) |

更多岗位与行业场景清单，请查看[适用场景详情](zh/getting-started/scenarios.md)。

## 与传统 AI 对话的区别

| 对比维度 | 传统 AI 对话工具 | SkyMythos 企业工作平台 |
| --- | --- | --- |
| 能力边界 | 只能对话与提供文字建议 | 能在隔离环境读取仓库、运行命令并连接受权工具 |
| 上下文准备 | 每次手动复制粘贴文档和要求 | 按工作空间授权实时召回已发布知识，任务启动冻结规格 |
| 执行方式 | 单一长会话混杂讨论与修改 | 区分即时对话、项目协同、分阶段研发 Flow 与定时 Run |
| 交付标准 | 输出一段文本回复作为结束 | 交付带原文引用、Artifact 产物、Code Diff 与检查日志的成果 |
| 能力沉淀 | 有效方法随个人聊天记录散失 | 沉淀为待人工确认的数字员工技能提案与可追溯知识版本 |

## 认识工作界面

登录 SkyMythos Web Console 后，工作台主要由四个协作区域组成（详情见[左侧导航栏与工作台布局](zh/features/workspace-guide.md)）：

| 界面区域 | 所在位置与核心功能 |
| --- | --- |
| 工作空间与账号 | 在左侧栏切换 Workspace，并通过账号入口管理个人偏好 |
| 左侧导航栏 | 切换一级模块，并在对应上下文侧栏中浏览会话、项目或功能分组 |
| 中央对话与工作区 | 承载对话消息流、项目任务创建表单、代码差异/产物明细或 Autopilot 流程编排视图 |
| 右侧助手与结果区 | 呼出全局平台助手（Platform Assistant）辅助问答或起草提案，以及查看执行详情、文件上下文与交付产物 |

## 建议阅读顺序

- **快速入门** (`zh/getting-started/getting-started.md`) — <Card title="工作台布局" href="/zh/docs/workspace-guide">认识导航、会话与项目上下文。</Card> <Card title="创建任务" href="/zh/docs/create-task">选择工作入口并组织指令。</Card> <Card title="任务管理" href="/zh/docs/task-management">查看状态并处理待办。</Card> <Card title="任务对话" href="/zh/docs/conversation">补充材料并控制运行。</Card> <Card title="结果查看" href="/zh/docs/results">核验产物、检查记录与引用。</Card> <Card title="高效使用技巧" href="/zh/docs/efficient-tips">用清晰指令与分段推进提升协作效果。</Card> </Cards> 开始使用前可先查看[版本对照](/zh/docs/licensing-and-support#editions)；如需企业版部署，可查看[版本与定价](/zh/pricing)并[预约演示](/zh/poc)确认需求。
