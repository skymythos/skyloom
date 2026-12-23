# Task Flow 创建 SOP

## 目标要素与严格 Schema 约束

1. **标识（`metadata.name`）、标题（`spec.title`）与用途（`spec.description`）**。`metadata.name` 必须匹配 `^[a-z][a-z0-9-]{0,62}$`。
2. **输入参数（`spec.inputs`）**：键值对映射；键名必须使用全小写 `^[a-z][a-z0-9_-]{0,62}$`（如 `target_url`），**每个输入对象仅允许 `type`（如 `string`）与可选布尔值 `required`，严禁写入 `description` 或 `default` 等未知字段**。
3. **编排节点（`spec.worknodes`）**：
   - 每个节点包含稳定小写 `id`（`^[a-z][a-z0-9-]{0,62}$`）、`title`、`kind`（`generated` 或 `template`）、`dependsOn` 与非空输出列表 `outputs`（例如 `[result]`）；
   - `kind: generated` 且未指定 `employee` 时，**必须显式填写 `model: task-default` 与 `prompt`**；
   - 超时必须写在 `attemptBudget: { timeout: PT10M }`，且**所有超时字段必须严格使用 ISO-8601 `PT#H#M#S` 格式**（例如 `PT5M`、`PT10M`、`PT24H`，严禁写 `5m` 或 `24h`）；
   - 人工完成审批必须使用 `completionApproval: { artifact: result, timeout: PT24H, onTimeout: fail-task }`，其中 `onTimeout` **仅允许 `"fail-task"`**，`artifact` 必须存在于当前节点的 `outputs` 中；
   - **严禁出现以下无效字段**：`readOnly`、`requireApproval`、`unitGate`、节点顶层 `timeout` 或 `description`。
4. **配套可复用 WorkNode**：若用户希望将核心节点单独沉淀为独立 WorkNode 资产，先生成主 `flow` 候选取得 `draftId`，再通过 `parentDraftId` 追加一个 `resourceKind: "worknode"` 的配套草稿。

## `prepare_resource_create__v1` Source 格式

```yaml
apiVersion: fusion.io/v1alpha1
kind: Flow
metadata:
  name: release-verify-flow
spec:
  title: 发布前验收与通知流
  description: 先静态核查再执行桌面交互验收，确认后投递摘要。
  inputs:
    target_url:
      type: string
      required: true
  worknodes:
    - id: check
      title: 检查清单与依赖核对
      kind: generated
      model: task-default
      prompt: 核对页面 {{{input.target_url}}} 的可达性、基础接口与权限配置，输出预检结论。
      attemptBudget:
        timeout: PT10M
      outputs:
        - result
```
