# Task Node（WorkNode）创建 SOP

## 权威职责边界与严格 Schema 约束

- `WorkNode` 只描述**可独立复用的执行单元定义**；服务端开启严格字段校验，**禁止任何未知字段**。
- `spec` 内联执行模式必填：`title`、`model`（默认 `task-default`）、`unitGate`（默认 `manual`）与 `prompt`；可选：`description`、`timeout`（如 `10m`）、`skills`（须使用 `name@version` 或 `name@latest`）、`mcp`、`allowSubagents`（无 `subagents` 时必须为 `false`）、`subagents`。
- 若改为雇佣 Employee（`spec.employee: { id: "<employeeId>" }`），则**不得同时设置 `spec.model` 与 `spec.prompt`**（应省略或留空）。
- **严禁出现以下无效字段**：`readOnly`、`outputs`、`requireApproval`、`inputs`、`dependsOn`、`id`、`kind`。
- 节点坐标、DAG `dependsOn`、Flow 输入映射与特定任务上下文属于上层 `Flow` 调用层，不应硬编码进通用 `WorkNode` 定义。

## `prepare_resource_create__v1` Source 格式

```yaml
apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata:
  name: ux-walkthrough-node
spec:
  title: 桌面体验走查节点
  model: task-default
  prompt: |
    按任务路径核对页面布局、操作语义与桌面视口，输出可复现的证据清单。
  unitGate: manual
  timeout: 10m
  allowSubagents: false
  skills: []
  mcp: []
```
