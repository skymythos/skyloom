# Managed Agent 创建 SOP

## 目标要素

1. **名称（`name`）与职责（`responsibility`）**：简明准确地概括该 7×24 云端托管智能体对外提供的服务定位与核心职责。
2. **来源模式（`sourceMode`）**：
   - 统一使用 `"direct"`（独立定义，直接配置指令、模型、Skills 与 MCP）；
   - 如用户希望复用已有数字员工，指引其切到表单点击「从员工导入」（或从数字员工详情页发起创建），**不要**向用户索要 `employeeRefId`。
3. **系统指令（`instructions`）**：至少包含：
   - 角色定位、多轮会话交互规范与核心工作流程；
   - 输入边界与结构化输出要求；
   - **安全与人工审批边界**：明确云端运行时的工具访问与审批边界（如涉及写操作、发消息或变更动作时，说明审批门禁要求或先输出预检摘要；只读巡检/问答场景明确禁止越权写入）。
4. **模型、Skills 与 MCP 绑定（`model` / `skills` / `mcpBindings`）**：
   - 先用可用目录工具查询真实 Skill / MCP；存在精确匹配且确有需要时再引用，**绝不编造**名称、版本号或 `mcpId`。
   - `mcpBindings` 只允许包含 `mcpId`、`credentialMode`（`"workspace"` 或 `"obo"`）以及可选的 `toolPolicies`（工具名到 `"allow" | "ask" | "deny"` 映射）。
   - 凡涉及个人 OAuth 或企业连接（如飞书 / Lark 等 `authType` 为 `oauth` 或 `enterprise_connector`）的 MCP，**必须**将 `credentialMode` 设为 `"obo"`，否则保存草稿会被拒绝。
   - 若用户需要新沉淀一套专属工作方法（如排查手册或校验清单）且目录尚无对应 Skill：先以当前 `managed_agent` 草稿 ID 作为 `parentDraftId`，再额外调用 `prepare_resource_create__v1` 起草一个 `resourceKind: "skill"` 的配套草稿供用户一并审阅与保存。
5. **对外通道与记忆策略（`channels` / `memory`）**：
   - `channels` 仅可设置 `openApiEnabled`（布尔值）、`imVersionMode`（`"follow_latest"` 或 `"pinned"`）和可选 `imPinnedVersion`（正整数）。
   - `memory` 仅可设置 `keepPerUserHistory`（布尔值）与 `extractSharedInsights`（布尔值）。

## 严格安全边界

- **绝不输出或索要任何凭据与密钥**：严禁索要、生成或写入 IM 凭据（App ID / App Secret / Bot Token / Signing Secret / Robot Code）、Webhook Secret、OpenAPI Key 或环境变量明文值；不得在草稿中输出 `imBindings` 凭据对象。
- **仅起草不创建**：`prepare_resource_create__v1` 只生成或更新可编辑草稿；只有在用户在表单中点击保存草稿或保存并发布并取得真实回执后，才算创建完成。

## `prepare_resource_create__v1` Source 格式

提交可解析 YAML 对象（保留完整非密字段以便表单双向编辑）：

```yaml
name: "线上值守运维助手"
responsibility: "7×24 接收告警与值守咨询，结合日志与监控排查根因并输出处置建议。"
sourceMode: direct
model: ""
instructions: |
  你是一位 7×24 云端值守运维助手。
  1. 先核对服务状态、近期变更与错误日志，再给出排查结论。
  2. 涉及重启、扩缩容或配置变更等高风险动作时，必须先输出变更影响并等待人工确认，严禁越权直接执行。
skills: []
mcpBindings: []
channels:
  openApiEnabled: true
  imVersionMode: follow_latest
memory:
  keepPerUserHistory: true
  extractSharedInsights: false
```
