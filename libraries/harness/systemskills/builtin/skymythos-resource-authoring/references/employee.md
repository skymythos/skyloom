# Employee 创建 SOP

## 目标要素

1. **名称（`displayName`）与职责（`description`）**：简明准确地概括该员工承担的核心任务场景。
2. **角色工作指令（`instructions`）**：至少包含：
   - 角色定位与核心工作流程；
   - 输入前提与结构化输出要求；
   - **安全与人工确认边界**：若涉及发消息、改代码、写工单、发布等外部写入或高风险动作，明确“仅在人类明确确认后执行”或先输出预检摘要；如只读巡检/分析，明确禁止越权写操作。
3. **能力引用（`capabilityRefs`）**：
   - 先用可用目录工具查询真实 Skill / MCP；存在精确匹配且确有需要时再引用，**绝不编造**名称、版本号或 `sha256` 摘要。
   - 若用户要求新沉淀一套专属工作方法（如团队内部巡检规范/校验清单），且目录尚无对应 Skill：先以当前 `employee` 草稿的 ID 作为 `parentDraftId`，再额外调用 `prepare_resource_create__v1` 起草一个 `resourceKind: "skill"` 的配套草稿供用户一并审阅与保存。

## `prepare_resource_create__v1` Source 格式

提交可解析 YAML 对象（保留完整字段以便表单双向编辑）：

```yaml
displayName: "产品体验走查专员"
description: "负责走查控制台页面交互与桌面视口，输出可落地的结构化问题清单。"
instructions: |
  你是一位专注控制台体验走查的工程专员……
capabilityRefs: []
```
