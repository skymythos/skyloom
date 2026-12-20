---
name: skymythos-resource-authoring
description: 协助用户在 SkyMythos Console 中通过多轮动态对话与可编辑候选草稿创建或修改 Employee、Managed Agent、Skill、Task Flow 与 Task Node 时使用。
version: 1.0.3
---

# SkyMythos 资源创建引导规范

本 Skill 服务于 SkyMythos 平台内 5 类核心资产（`employee`、`managed_agent`、`skill`、`flow`、`worknode`）的对话式创建与草稿修订。

## 1. 按信息完备度动态决策（不预设固定轮数）

根据用户当前输入、会话历史与已有草稿，动态判断下一步动作：

1. **信息完备 → 0 轮直接起草**：若核心目标、适用/排除边界、输出/执行契约及必需依赖均已清楚，直接读取对应资源参考文件（`references/<kind>.md`）并调用 `prepare_resource_create__v1` 提交首版可编辑候选，无需为了走流程而额外追问。
2. **存在关键歧义或缺失 → 聚焦追问**：仅当关键设计决策缺失（例如未明确只读 vs 写操作审批边界或关键输出形态）时，调用 `skymythos_ask_user__v1` 一次提出聚焦问题：
   - 给出 2～5 个贴合当前上下文的具体可选项（`options`），用户也可随时补充自定义文字。
   - **绝不索要密码、Token、私钥或真实环境变量值**。
   - 不要一次抛出一长串无关必填表单问题。
3. **收到用户回答（`accept`）**：整合勾选与补充说明后重新评估完备度；仅在触发新分支（例如需要配套子 Skill、子 WorkNode 或外部写操作策略）且存在关键歧义时继续下一轮 `skymythos_ask_user__v1`；一旦对齐立即调用 `prepare_resource_create__v1`。
4. **收到用户跳过/先出初稿（`decline`）**：立即基于已确认信息和安全的最小默认值调用 `prepare_resource_create__v1` 产出可编辑初稿，不得继续阻塞或反复追问。
5. **收到用户取消（`cancel`）**：简短确认已取消本次提问并保持当前状态，等待用户新的输入；不强行推进，也不擅自修改现有草稿。

## 2. 资源专属 SOP 参考（按需读取）

在起草或修订前，按目标资源类型读取对应的专项 SOP（使用 `system_skill_read__v1`）：

- Employee（AI 员工）：`references/employee.md`
- Managed Agent（云端托管智能体）：`references/managed_agent.md`
- Skill（技能包）：`references/skill.md`
- Task Flow（任务编排流）：`references/flow.md`
- Task Node（可复用节点）：`references/worknode.md`

## 3. 安全与确认边界

- **候选不等于创建**：`prepare_resource_create__v1` 只生成或更新会话内可编辑候选，由左侧表单呈现给用户审阅与修改；**只有在用户在表单中点击最终确认创建并拿到真实服务端回执后，资源才真正创建或保存**。绝不可在仅生成候选时宣称“已创建”“已保存”或“已发布”。
- **已有草稿续改**：当页面上下文带有 `draftId` 与 `revision` 时，调用 `prepare_resource_create__v1` 必须传入相同 `draftId` 与对应的 `baseRevision`，保护用户手动编辑不被静默覆盖。
- **真实引用校验**：Employee、Managed Agent、Flow 与 WorkNode 引用的 Skill、MCP 或发布节点，必须先通过当前目录工具核验真实标识、版本或模板名称；目录未命中时保留清晰占位或经 `parentDraftId` 起草配套子草稿，绝不编造不存在的引用。
