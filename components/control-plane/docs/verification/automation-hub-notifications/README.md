# Automations Hub 节点与共享通知连接验证

当前实现覆盖后端合同、Hub 节点、共享通知连接和 Console 页面。以下分别记录后端目标、有限模型与页面接入的验证；旧字段兼容入口已移除。

## 可执行目标

1. 作者节点只能引用 Hub 的固定发布与任务；角色指令、模型、CLI 和能力摘要由服务端解析，不能由作者覆盖。
2. 雇佣分配同时保存节点绑定和幂等回执；同键同请求返回原回执，同键不同请求冲突。草稿更新不改变已发布版本。
3. Run 的触发者与执行主体分开记录。派发、恢复、每节点与每次重试前核验当前主体、Hub 授权和冻结摘要。模型只使用所属工作区的冻结凭据。
4. 平台连接由平台管理员管理并明确授权工作区；工作区连接由本地管理员管理。业务使用选项与 Run 查询均不返回 URL 或密钥。
5. 准入固定连接版本和导出规则；轮换不改投旧 Run。发送时同时检查冻结版本及当前权限，禁用、撤权或收窄导出字段阻止后续派发。
6. Run 终态与结果事件原子提交；事件投递投影失败可重试。通知使用持久发件箱，独立退避重试，稳定事件 ID 支持接收端去重，绝不重新执行 DAG。

## 有限状态检查

在仓库根目录运行：

```bash
python3 components/control-plane/docs/verification/automation-hub-notifications/model.py
python3 components/control-plane/docs/verification/automation-hub-notifications/notifications_model.py
```

模型输出同目录中的 `results.json` 和 `notifications_results.json`。当前主模型检查 17,559 个状态、52,300 条迁移及 4,097 种作者 schema 组合，并要求 14 种错误实现分别产生反例；通知模型检查 1,184 个状态、3,312 条迁移，并要求 6 种错误实现产生反例。健康路径示例单独检查，避免只有拒绝路径的模型虚假通过。

这些检查证明有限模型中的安全性质，不能单独证明生产实现、任意节点规模、持续故障下的活性或外部副作用恰好一次。通知模型以每目标最多两次发送抽象重试；生产的 9 次预算由真实 PostgreSQL 测试验证。具体工作区 ACL 由领域和 HTTP 测试验证。

## 生产代码的验证对应

| 目标 | 真实行为验证 |
| --- | --- |
| 作者不能覆盖 Hub 角色与执行配置 | `TestAuthoredNodesRejectEmployeeInlineAndLegacyExecutionFields`、`TestHubPlanCannotBeReplacedByAuthorExecutionFields` |
| 固定发布、模型和 CLI，工作区凭据隔离 | `TestCoworkHubUsesExplicitReleaseModelRuntimeAndCapabilities`、`TestCoworkRunsCarryFrozenWorkspaceCredentialsPostgres` |
| 原子分配与丢回执重放 | `TestHubAssignmentIsAtomicConcurrentAndIdempotent` |
| 主体隔离、撤权、摘要与代次绑定 | `TestRunUsesFrozenExecutorAndRechecksHubAtDispatch`、`TestAttemptAuthorizationRejectsRevocationTamperingAndStaleGeneration`、`TestAttemptAuthorizationAllowsOnlyItsPendingRecovery` |
| 每节点及重试前授权 | `TestRemoteAuthorizationBeforeEachNodeAndRetry`、`TestAttemptAuthorizationHTTPBindsPlanAndRefusesMalformedCalls` |
| 角色指令不参与任务模板展开 | `TestHubRoleInstructionsAreNotTaskTemplates` |
| 连接 ACL、密钥加密、版本 CAS 与事务回滚 | `TestPlatformSharingIsExplicitAndWorkspaceConnectionsAreIsolated`、`TestEncryptionMetadataBindingAndPublicResponses`、`TestPostgresConcurrentCASAndVersionTransaction` |
| 固定目标与密钥，当前撤权生效 | `TestRunAdmissionFreezesReusableConnectionAndHidesItsDestination`、`TestNotificationRotationFreezesTargetAndSecretAndRevocationStopsRetry` |
| 终态、事件、投影失败原子性 | `TestTerminalEventAndNotificationProjectionRollbackAtomically` |
| 重试预算、回执丢失与身份稳定 | `TestNotificationRetryBudgetAndLostReceiptKeepIdentity`、`TestDeliveryRetryDoesNotRerunDAG` |
| 单连接池中投影与投递无嵌套连接等待 | `TestNotificationProjectionAndDeliveryWorkWithOneDatabaseConnection` |
| 超大导出不会阻塞队列 | `TestOversizedNotificationBecomesDeadAndDoesNotBlockOtherEvents` |

PostgreSQL 测试要求 `FUSION_TEST_DATABASE_URL` 指向临时测试数据库。缺失变量时测试会明确 skip，不能将 skip 视为已验证。可执行入口包括根目录 `make test-postgres`、`scripts/quality/go-check.sh lint <base>` 和对应模块的 `go test -race`。CI 当前不可运行，合入前以本地门禁结果为准。

## 本次本地验收

2026-10-27：核心控制面和通知 HTTP 测试使用临时 PostgreSQL 16，并通过 `go test -race`；Runner 执行应用、ACP、授权传输适配和组合根、共享合同的竞态检查通过。改动 Go 包静态检查均为 0 issues，组件边界、OpenAPI 生成一致性、Helm lint 和 `git diff --check` 通过。改动行覆盖率通过 80% 门禁（报告显示 82%）。

前端已按同日确认的方案完成：复用现有页面框架、画布、Drawer、Dialog 与选择器，采用白底和黑色交互强调。Automations 的作者合同只保存 Hub 固定发布引用与任务、运行配置；新增节点先选 Hub，更换已有节点先保存任务，再调用串行、带 CAS 与幂等键的分配接口。回执失败时保留请求并锁定编辑，重试不会用旧引用覆盖分配结果。

平台与 Workspace 共用通知连接管理表单；普通流程作者只查询安全选项。管理表单保留 CAS 冲突输入，密钥留空省略写入，创建使用稳定 ID。流程配置终态事件与受限导出字段，运行页独立显示通知投递和重试。Employee 中转、旧内联节点编辑器、模型手选与旧 Webhook 配置入口已移除；Employee 的其他后端领域与原 Workflow 不属于本次迁移范围。

前端验证：`pnpm --dir components/console/web check` 与 `build` 退出码为 0；Vitest 全量 467 个文件、4310 项通过，保存状态、Hub 节点命名和路由调整后，相关 16、43、25 项分别复验通过。V8 报告结合包含未跟踪新文件的 diff，改动行覆盖率 92%（283 行，21 行未覆盖）。控制面 cowork、notificationconnection 与 operation 三个 HTTP 包测试通过。API 投递读合同已修正为 `connectionId`、`runId`、`lastError`，并重新生成客户端。

本机 Chrome 对 production build 使用网络边界 fixtures 验收：1024/1440/1920/2300 宽度无页面横向溢出；1024 宽、900/600/400 高度下嵌套 Hub 弹窗位于视口内，操作区可达；80 个候选的真实滚轮位移为 0 → 580 → 0。验证直接输入、分配前任务保存、嵌套选择器 Escape、密钥不回显和留空省略，以及黑色主按钮 computed style（rgb(23,23,23)）。页面异常为 0。当前机器的截图和 evidence.json 位于 `/private/tmp/fusion-front-browser/`。这些浏览器 fixtures 不代表真实认证、模型执行、IM 或外部 Webhook 业务 E2E。

CI 未运行；没有提交、推送或部署。

## 参数化触发工作面

2026-10-27：按确认的精简交互稿实现 `agents/flows/:flowId/run`。列表和编辑页统一进入此工作面，触发后在原路径查询状态和结果，Run ID 保存在查询参数中。页面复用 PageFrame、PageColumn、Tabs、Table、输入控件和 Monaco，默认只保留标题、输入、操作和结果；节点过程、原始数据及次要操作按需展开。

正式运行读取选定的 `cowork/revision-get`，并把固定发布版本交给 `cowork/run-create`；试运行在离开编辑页前先保存未完成的草稿，再使用 `cowork/run-trial`。保存失败保留编辑页。状态通过 `cowork/run-get` 每 4 秒查询，终态后停止；取消走 `cowork/run-cancel`，审批和产物下载复用现有接口。

参数表格与 JSON 双向切换，保留原始类型、可选字段和嵌套结构，格式错误保留原文。字段类型、必填约束和顺序在定义读取及保存中保留；跨运行状态输入不可由调用方覆盖。Run 查询和重新运行均保留数字、布尔值和对象。输入变化按内容比较，兼容 Go JSON 对对象键排序。发起时固定输入快照，结果不确定时保留请求正文及幂等键，恢复请求期间锁定参数，明确拒绝后允许修改并生成新键。

验证：类型/i18n 检查和 production build 退出码 0；Vitest 全量 469 文件、4352 项通过，补齐平台输入比较后 15 项状态回归复验通过；本轮增量覆盖率 97%（181 个可执行改动行，4 行未覆盖），基于本轮开始时的工作区快照，包含新文件。覆盖率以全量 V8 报告为基础，按文件替换最新状态回归的覆盖数据。组件边界、新文件长度和 `git diff --check` 通过。

Chrome 在最终 production build 验证表格/JSON 双向切换、`0`/`false`/对象、错误输入保留、输入快照、排队到终态、同请求恢复及取消；1024/1440/1920/2300 四档桌面无页面横向溢出，结果正文在 900px 高窗口内可见，主按钮为 rgb(23,23,23)。页面异常为 0。截图和请求证据位于 `/private/tmp/fusion-run-browser/`，覆盖率在 `/private/tmp/fusion-run-diff-cover.md`。

浏览器使用真实前端、HTTP 客户端和网络边界 fixtures；此项不证明真实认证、Agent/模型执行或外部通知 E2E。现有后端协议及执行语义继续由上文的后端测试支撑。CI 未运行；未提交或部署。
