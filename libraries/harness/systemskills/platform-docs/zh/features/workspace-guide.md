# 工作台布局

> 熟悉 SkyMythos Web Console 的四区空间结构、左侧一级主导航栏、上下文侧栏与个人界面偏好。

> 官方文档：https://skymythos.ai/zh/docs/workspace-guide/

SkyMythos Web Console 将日常协作、研发交付、能力资产管理与平台运维整合在统一工作台中，并根据登录成员的平台与工作区有效权限呈现对应入口。企业版还可配置自定义角色。

## Console 四区空间结构

1. **左侧一级主导航栏**：切换工作空间与主要功能模块，支持折叠和展开。
2. **二级上下文侧栏**：在一级栏右侧显示当前模块的功能分组、会话列表或项目导航树，宽度可调整。
3. **中央工作区**：显示当前对话、任务、编辑器或产物。
4. **上下文与助手面板**：按需查看项目文件、记忆、运行详情或平台助手。

> **界面说明**：图：SkyMythos Web Console 四区协同空间布局标注
> - 1. **工作空间与主导航**：切换工作空间与主要功能模块。
> - 2. **会话与项目导航**：浏览 SkyBot 会话、项目与任务入口。
> - 3. **目标输入框与上下文**：输入目标并选择模型、上下文和运行环境。
> - 4. **项目协作、工作区与记忆**：查看项目协作、工作区、AGENTS.md、项目记忆及运行实况。

## 一级导航模块速查表

左侧主导航收起时显示图标，可用左上角按钮展开完整入口名称。选择模块后，在旁边的侧栏继续选择项目、会话或具体功能。左下角的头像菜单用于管理个人账号。可见入口取决于你的权限和部署配置；表中“SkyBot → 任务”为二级入口。

| 导航位置 | 控制台相对路径 | 常用操作 |
| --- | --- | --- |
| [收件箱](zh/getting-started/task-management.md) | `inbox` | 处理审批和待办，跟进任务进度。 |
| [SkyBot](zh/features/projects.md) | `chat` | 开始会话，并在侧栏查看定时任务、任务、Quick Chat、Projects 和已归档内容。 |
| [SkyBot → 任务](zh/features/engineering-suite/tasks.md) | `tasks` | 查看研发任务，选择流程模板。 |
| [数字员工](zh/features/employees.md) | `my-ai?section=employees` | 配置员工职责、技能和可用工具。 |
| [托管代理](zh/features/autopilot-suite/autopilot.md) | `agents/managed` | 管理代理版本、会话与接入通道。 |
| [自动化](zh/features/autopilot-suite/automations.md) | `agents/flows` | 编排流程，试运行并查看轨迹。 |
| [知识库](zh/features/knowledge-suite/knowledge.md) | `knowledge` | 查找、整理并发布团队资料。 |
| [能力市场](zh/features/marketplace-connectors.md) | `marketplace?type=mcp` | 浏览可复用的技能与 MCP 工具。 |
| [云电脑](zh/features/dev-environments.md) | `development-environments` | 管理云电脑和本机连接。 |
| [托管环境](zh/features/autopilot-suite/autopilot.md) | `agents/environments` | 为代理配置共享运行环境。 |
| [连接器](zh/features/connectors.md) | `connectors` | 授权外部服务并检查连接状态。 |
| [观测](zh/features/observability.md) | `observability` | 核对运行记录、用量与费用。 |
| [团队](zh/features/administration.md) | `settings?section=team-overview` | 管理成员和团队权限。企业版可在[角色与权限](zh/features/roles-permissions.md)中配置工作区角色。 |
| [平台](zh/features/administration.md) | `settings?section=platform-home` | 由平台管理员配置企业身份等全局设置。 |

## 个人账号、偏好设置与工作空间切换

- **切换工作空间**：在左上角切换器选择你有权进入的任意 Workspace（个人默认工作空间显示为 `Default`）；切换后，侧栏的项目、任务、知识库与连接状态会自动切换至目标工作空间作用域（个人云电脑保持按用户全局唯一）。
- **语言、主题与对话详情偏好**：支持中/英文界面切换、浅色/深色/跟随系统主题，并在 `/account/preferences` 中配置对话展示模式（`chatDetailMode`，默认展开 `verbose` 过程详情）及 SkyBot 个人扩展同步。
- **个人资料、1:1 企业 IM 绑定与凭据入口**：点击头像菜单可进入 `/account/profile#login-methods` 完成 1:1 企业 IM（飞书、Lark、Slack、企业微信、钉钉）账号绑定与登录方式管理、修改密码或直达个人模型/Git 凭据配置。
- **交互式产品引导**：工作台提供内嵌交互式 User Guide，帮助新成员按模块一步步上手工作台关键操作。
