# SkyMythos 合同映射

本页是候选 Skill 的适配说明，不定义新 API。调用时以平台实际提供的 Schema、工具和授权为准。

## 两种使用方式

- 设计研究或计划评审：可以输出人可读的节点表、交付合同和改进建议。
- 自动规划生成阶段：输出当前严格 Proposal JSON。当前核心字段是 source、explanation、confidence、risk、worknodes；节点字段包括 id、title、kind、model、prompt、template、dependsOn、inputs、outputs、skills、mcp、promoteChanges。必填项、空值形状及可用字段以本次 Schema 为准，不能从本页推导版本兼容性。

生成节点可以直接用 prompt 完成 coding，无需为每个框架查找 Skill。Skill/MCP 必须是已查询、已发布且当前获授权的精确资产；模型从当前允许集合选择，不硬编码某个供应商或型号。

## 设计信息如何映射

| 设计信息 | 当前生成阶段的表达 | 边界 |
| --- | --- | --- |
| 为什么分离节点 | explanation 简述 | 不伪造 decompositionReason 字段 |
| 节点目标、验收、修改范围 | prompt | 文字要求不是运行时强制门禁 |
| 产物交接 | outputs 与 inputs | 命名声明不是实际产物已存在的证据 |
| 上游消费 | inputs 的 producer-id.output；dependsOn 声明直接执行前置 | 生产者须为可达祖先且声明该输出；A→B→C 中 C 可读 A.report，无须 A→C，不得自引用或读取无顺序保证的节点 |
| Task 内代码推进 | promoteChanges 布尔值 + 有序依赖 | 不包含远端发布或多分支 merge；Runner CAS 防止过期覆盖 |
| 完成审批、产物 Schema、重试策略 | 已授权模板及控制面实际允许的合同 | Go 结构支持的字段不必然对模型的 Proposal Schema 开放 |
| 动态改图、条件展开 | 当前能力检查后的建议 | 没有受治理接口时不输出可执行改图承诺 |

生成方案经过平台校验、实时授权和冻结，Task Snapshot 不会自动成为市场资产。编辑器的 YAML Draft 和生成器的 Proposal 是不同调用合同；需要修改 Draft 时遵循该 Design Session 的工具，不把 YAML 直接作为 Proposal 响应。

## 不变条件

用户授权的交付范围、精确资产版本与摘要、Task 执行基线和已产生证据须可追溯。失败后重试不得伪造新授权；新 revision 不能覆盖历史执行事实。自动接受计划与允许执行发布、合并、部署等外部动作分开处理，依当前用户授权及平台策略。

## Task 内代码推进合同

生成 Schema 要求显式 promoteChanges。实现或修复节点设为 true 才会在通过执行检查后将代码推进到 Task 分支；只读分析和验证为 false。Planner 与新任务创建边界核对所有 true 节点通过依赖完全有序，不允许独立推进分支。只读节点可以并行。

Runner 每个 attempt 从准备时冻结的 Task 分支 revision 建独立 worktree；promote 使用 Git CAS 及快进检查，相同 revision 幂等，过期 attempt 不覆盖已完成代码。后继在依赖完成后创建 attempt，继承前序已推进的源码。输入 artifact 本身不合并代码。

更新前已冻结节点缺省 false 仍保持原值，不重写历史快照或自动提升权限。template 与 Release 仍需按精确合同解析；不通过生成字段篡改发布定义。Task 分支推进不是 Git 远端 push/MR/merge/deploy 权限，最终交付仍需要现有受治理合同。

历史 Manifest/冻结图的读取和恢复保持旧版兼容，不因新计划规则重新拒绝；运行时 CAS 仍防止过期覆盖。
