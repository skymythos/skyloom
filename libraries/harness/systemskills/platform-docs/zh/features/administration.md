# 团队与平台管理

> 管理组织级与工作空间级双层角色权限、团队模型配额与成本、沙箱运行时集群以及飞书/Lark/Slack/企业微信/钉钉企业 IM 接入。

> 官方文档：https://skymythos.ai/zh/docs/administration/

SkyMythos 将治理权限划分为**工作空间团队设置（Team Settings）**与**全组织平台管理（Platform Settings）**两层，确保日常研发与业务团队享有自治协作空间的同时，基础设施、安全策略与外部连接始终在组织级边界内可控运行。

## 双层角色权限

社区版和企业版都提供平台级 `Admin`、`Operations`、`Member` 与工作区级 `Admin`、`Member`、`Viewer` 内置角色。平台管理和工作区协作各有授权范围，私有内容仍受资源访问规则约束。

<Enterprise /> 企业版增加细粒度权限矩阵、全局模板、工作区专属角色、多角色分配和权限变更审计。查看[角色与权限](zh/features/roles-permissions.md)了解内置职责、配置步骤与授权保护。

> **成员账户禁用与删除语义**
> 成员列表可能包含服务身份；管理成员前请核对身份类型及权限。**禁用账户**保留历史成员关系且可随时恢复；**删除账户**会撤销所有登录与成员关系，并保留带删除时间戳与操作者的永久墓碑记录，不可重新启用。删除后释放的邮箱可用于注册全新 UUID 账号，但历史权限与私有数据不会随邮箱转移。

## 团队设置：工作空间治理（Team Settings）

有相应权限的成员可通过一级导航 **团队**管理日常团队协作规则：

- **成员管理与移出**：邀请或调整成员的工作区角色。企业版支持邀请时分配多个角色及自定义角色。移出成员仅撤销当前工作区的访问权，不影响平台账户及其他工作区。
- <Enterprise /> **角色与权限**：查看全局模板或创建本工作区角色，详见[配置与分配](zh/features/roles-permissions.md)。
- **成员用量**（`team-members`）显示成员活跃度和 Token 消耗。
- <Enterprise /> **成本分析**（`team-cost`）按成员汇总已知模型费用，方便管理员核对团队开支。
- **统一 OpenAPI Keys（`openapi-keys`）**：通过权限范围工作台（Scope Workbench）按工作空间签发统一 API Key，统一覆盖 Autopilot 执行、Automation Flow、知识同步与已发布知识检索，替代历史零散单点 Token。详见[统一 OpenAPI Keys](zh/features/openapi-keys.md)。
- **模型配额与共享凭据**：配置当前工作空间允许使用的模型列表与配额策略（`workspace-settings?section=models`），维护工作空间受控共享凭据与安全策略（个人默认空间显示为 `Default`）。

> **界面说明**：工作空间团队设置（Team & Workspace Settings）：成员权限、用量成本与工作策略治理入口
> - 1. **团队管理导航**：管理成员、用量、配额和 OpenAPI 密钥。企业版另有成本分析。
> - 2. **工作空间基本信息**：编辑工作空间名称与描述。
> - 3. **保存设置**：保存工作空间基本信息。

## 平台设置：组织基础设施与企业集成（Platform Settings）

组织管理员或运维人员可通过 **平台**维护部署级底座：

#### 沙箱运行时与集群

在 `环境` 分组下统一管理：
- **Sandbox 集群与标准 E2B 池**：配置内置 Kubernetes `agent-sandbox` 集群，或通过控制面标准 E2B 协议接入外部多集群云沙箱池（`e2bpool`）。
- **运行时基础镜像**：按 SkyBot 开发机、Tasks 研发流与 Automations 分别维护兼容的镜像模板与升级计划。
- **运行实例监控**：在 `runtimes?view=overview` 集中查看当前活跃沙箱实例与负载健康情况。

#### 模型与记忆底座

在 `模型服务` 分组下统一管理：
- **MaaS Gateway**：维护全局 LLM Gateway 与三层 Embedding 源目录及平台托管凭据。
- **Assistant 运行时设置（`platform-chat-agent`）**：配置全局平台助手使用的运行时、后端模型与受控能力边界。
- **记忆引擎（Memory）与 5 类 Agent CLI**：管理基于 PostgreSQL 与异步检索投影的 Mem0 记忆后端参数，以及受控的 Agent 运行时目录（`Claude Code`、`Codex`、`Qwen Code CLI`、`Pi`、`DeepSeek`）。

#### 企业 IM 登录与连接器

在 `组织与集成` 与 `连接器管理` 中管理企业 SSO 与文档入口：
- <Enterprise /> **角色与权限矩阵**：治理平台角色、全局工作区模板、IdP 组映射与权限变更审计。
- **飞书 / Lark、Slack、企业微信与钉钉接入**：在 `平台 → 企业身份` 统一维护五类组织渠道。飞书、Lark 与 Slack 支持企业 SSO 与单回调（`/auth/enterprise/feishu/callback`、`/auth/enterprise/lark/callback`、`/auth/enterprise/slack/callback`）；各渠道机器人统一在 **Managed Agents → 概览 → 接入通道 → 配置** 绑定并由多副本租约（`autopilotim`）托管，个人可在 `/account/profile#login-methods` 完成 1:1 IM 账号绑定。详见[企业 IM 接入总览](zh/im-integration/index.md)。
- **自动开户策略（Auto Provision）**：开启时为新身份创建账户并加入 `Public Workspace`。企业版登录时如返回匹配的外部组，组映射还可追加角色。关闭自动开户时必须预先存在显式 `IdentityLink`，平台不会凭同邮箱自动合并账户。详见 [IdP 组映射](zh/features/roles-permissions.md)。
- **内置飞书 / Lark MCP 权限**：授权读取用户身份支持的权限范围，实际访问边界由供应商后台开通权限决定，平台只记录授权返回的真实权限事实。
