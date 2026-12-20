---
type: Architecture Decision
title: 全链路 Durable Execution 与跨休眠恢复架构
description: 规定覆盖五大原生 ACP 运行时与无状态网关模型的三段式 DurableWait 原语、六个业务域唯一状态权威、安全不变量与分阶段验收边界。
tags: [durable-execution, acp, agent-runner, automation, local-connector, oauth]
status: stable
updated: 2026-11-29
sources:
  - id: agentruntime-catalog
    resource: ../../../libraries/agentruntime/catalog.go
    title: 五大原生 ACP 运行时目录与 RestoreACP 接入
  - id: clibroker-authorization
    resource: ../../../libraries/clibroker/authorization.go
    title: 连接器授权通知结构化契约
  - id: native-session-runtime
    resource: ../../../components/agent-runner/internal/agentsession/native_session.go
    title: 原生 ACP 运行时权限请求与超时治理
  - id: agentconversation-execution
    resource: ../../../components/agent-runner/internal/agentconversation/execution.go
    title: 本地 SQLite 会话存储、恢复与 Thread/Member 检查点
  - id: local-connector-daemon
    resource: ../../../components/agent-runner/internal/localconnector/daemon_handlers.go
    title: 本机连接器持久化作业目录与断线附着
  - id: member-execution-ledger
    resource: ../../../components/agent-runner/internal/execution/managed/member_execution.go
    title: 协作成员持久子执行账本与中断恢复
  - id: automation-external-wait
    resource: ../../../contracts/automation/v1/external_wait.go
    title: Automation RunJournal v2 与 ExternalWait 契约
  - id: control-plane-auth-waits
    resource: ../../../components/control-plane/internal/bot/chat/authorization_waits.go
    title: 控制面连接器缺授权持久等待与自动唤醒协调器
---

# 全链路 Durable Execution 与跨休眠恢复架构

## 背景

在个人云电脑、群沙箱会话、Project Thread、Runner 员工协作、本机 `local-connector`、Automation 编排与连接器 OAuth 场景中，旧实现将部分长耗时或人工等待态绑定在临时进程内存或短超时 HTTP 连接上，导致如下问题：

1. 运行时适配器默认短超时（如 Pi 扩展 bridge 使用 Node 全局 `fetch` 触发 Undici `300s` `headersTimeout`，`qwen-code` 内置 MCP SDK 使用 `60s` 默认超时）误杀人工等待。
2. `session/request_permission`、Thread 多 Pass 状态、成员协作子执行与连接器缺授权等待依赖当前存活进程，在云电脑空闲休眠、容器升级或断网重连后丢失上下文或直接标为失败。
3. Automation 外部长等待（员工委派、独立 Task、Webhook 回调）无法像开始前审批那样导出运行日志并回收父 Sandbox，且等待期间持续消耗 `Policy.TimeoutMinutes`。

## 决定

### 1. 自建 Go/ACP `DurableWait` 三段式原语而不引入 `@earendil-works/pi-durable`

借鉴 [automation-approval-waits-reuse-recover.md](/technical/adr/automation-approval-waits-reuse-recover.md) 与 `pi-durable` 的“Checkpoint 先落盘、等待态与活跃进程解耦、凭幂等键与写屏障从检查点续接”语义，但**不在 Sandbox 内引入 `@earendil-works/pi-durable` npm 包**：

1. **统一覆盖全运行时**：[agentruntime 目录](/technical/adr/pi-native-runtime.md)注册的全部 5 个原生 ACP 运行时（`codex`、`claude`、`pi`、`deepseek`、`qwen`）均通过统一的 `RestoreACP`（`session/load` / `session/resume`）与 Go 侧会话执行恢复恢复上下文；经 Gateway 接入的无状态模型（DeepSeek / Qwen / OpenAI / Anthropic）自动继承宿主运行时恢复能力。
2. **单一事务权威**：所有检查点、等待意图与事件游标统一归并到既有的域权威存储（Go Runner 本地 `conversations.sqlite` / 控制面 PostgreSQL / 本机作业目录），不额外引入独立的 JS checkpoint SQLite 造成状态分裂。

三段生命周期模型与 [Agent 通用结构化提问与执行等待](/technical/adr/agent-user-question-and-wait.md) 保持同构：
- **Durable Intent & Checkpoint**：包含幂等键、参数摘要（`inputSha256`）、`nativeSessionId` 与单调 `revision`。
- **Ephemeral Live Wait**：进程在线时走内存等待通道快速返回；进程退出、重启或休眠仅将运行等待标志置为 `interrupted`，禁止将“断联/超时”直接写回业务 `rejected` 或 `failed`。
- **Demand Wake & Recovery**：环境在线但Live Wait中断时优先按 `RestoreACP` 恢复会话与受控凭证续接；环境休眠时先由控制面唤醒再交付恢复。

### 2. 六个核心域与唯一状态权威划分

| 切片 | 能力域 | 唯一状态权威 | 核心机制 |
| --- | --- | --- | --- |
| **Slice 1** | 工具权限审批持久化（5 运行时） | Runner `conversations.sqlite`（`permission_requests`、`permission_commands`） | 修复 `pi-acp`/`qwen`/`codex`/`claude`/`deepseek` 桥接长等待超时；休眠唤醒签发绑定 `(conversationId, continuationTurnId, toolName, inputSha256)` 的单次 `ApprovedToolGrant` 并消费即焚 |
| **Slice 2** | 本机 `local-connector` 长作业 | 控制面 PostgreSQL `local_connector_jobs` + 本机 `~/.skymythos/connector/jobs/` | 确定性 `jobId`（`sha256(user+turn+call)`）、`waiting_online` 等待重连、`job.sync` 按 PID 与启动时间重附着、10s 续租解除 `120s` HTTP 上限 |
| **Slice 3** | Project Thread 多 Pass 自检 | `conversations.sqlite` Turn 文档（`threadPassState`） | 每个 Pass 终态事务落盘 `completedPasses`，重启通过 `RestoreACP` 从 `completedPasses + 1` 续接，保留 `maxPasses = 3` 预算并在首轮提示只读核对磁盘 |
| **Slice 4** | Runner 员工协作持久子执行 | `conversations.sqlite`（`member_invocations`） | 移除 10 分钟硬上限；中途提问/权限审批转 `input_required` 并释放占用；跨重启扫描未终态成员恢复后由控制面 `ReconcileCollaboration` 幂等续接主会话 |
| **Slice 5** | Automation 外部长等待（`RunJournal` v2） | 控制面 PostgreSQL + `RunJournal` v2（向后兼容读取 v1） | 四类 `ExternalWait` 受理即挂起、并行分支收敛后释放父 E2B Sandbox；冻结 `active_elapsed_ms` 暂停扣除 `Policy.TimeoutMinutes` 并受独立 `wait_expires_at`（默认 7 天）约束 |
| **Slice 6** | 连接器 / OAuth 缺授权自动唤醒 | 控制面 PostgreSQL `chat_authorization_waits` + `notification` SSE 触发器 | 在 `git` / `lark` / `tracker` / `custom_mcp` OAuth `Complete/Finish` 事务提交后 CAS 匹配等待项，复验主体与 Workspace 实时权限、按需唤醒沙箱、通过 `RestoreACP` 与最新短租约凭据续接，Console 以礼貌实时区 `role="status"` 更新状态并保留“手动立即继续”兜底 |

### 3. 四条不可破坏的安全与一致性不变量

1. **单写者屏障与严格 CAS**：Runner 内校验 `RuntimeGeneration` + `revision`，Automation 校验 `(runId, generation, waitRevision)`，OAuth 等待校验 `(waitId, revision)` 与幂等键，迟到的旧进程响应一律拒绝。
2. **最小授权作用域绑定**：`ApprovedToolGrant` 禁止通配符放行，必须同时匹配 `(conversationId, continuationTurnId, toolName, sha256(normalizedInput))`，消费一次立即置为 `consumed`。
3. **长期凭据零落盘**：所有 Journal、SQLite Checkpoint、`permission_requests`、`chat_authorization_waits`、SSE 与日志均只保留连接器标识/版本与摘要，禁止保存明文 API Key、Access Token 或 Refresh Token。
4. **唤醒与恢复时复验主体权限**：跨休眠、重启或长等待恢复时，控制面必须实时重新解析用户对 Workspace、Conversation 与 Connector 的访问权限；权限撤销则取消等待并拒绝恢复。

## 后果

- 个人云电脑、`local-connector`、Project Thread、成员协作、Automation 外部长等待与 OAuth 缺授权唤醒共享同一套检查点先落盘与恢复边界语义。
- 旧版 `RunJournal` v1 与遗留 `.fusion/member-executions/*.json` 继续保持只读兼容性，不影响存量运行恢复。

## 验收与证据边界

- **已验证（本地门禁与集群部署）**：Slices 1–6 已通过仓库完整 `pre-push` 门禁（`go-lint`、`go-test`、`-race`、`go-build`、`reachability`、`agent-skills`、`new-file-length`、`gate-tests` 与 Console `web-check`/`web-test`/`web-build`），完成 `linux/amd64` 控制面与运行时镜像构建及 4 项镜像 smoke 脚本，并在 `minikube-ubuntu` 完成无备份 Helm 升级（至 Revision 63），`/healthz` 与 `/readyz` 均返回 `200`。
- **未验证项**：外部真实飞书/GitHub/GitLab/Atlassian 生产 OAuth 回跳、真实物理睡眠后端到端人工交互与 IM 长连接业务 E2E 需在真实外部凭据环境下另行验收，不能由单元测试与健康检查替代。
