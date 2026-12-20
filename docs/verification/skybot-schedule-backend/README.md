# SkyBot 定时任务后台唤醒、长时运行与对账形式化验证

本目录保存 SkyBot 定时任务后台并发状态机（休眠沙箱唤醒、24 小时以上长时运行保活、15 分钟失联回收、控制面重启兜底对账与收件箱状态投影）的 TLA+/TLC 模型检验与 Lean 4 无界定理证明。

## 为什么做这组验证

定时任务跨越控制面 Poller、沙箱唤醒队列、沙箱 Runner 与只读后台对账器，重点防止以下线上故障：
1. 沙箱运行长时任务（例如 24 小时以上）期间被闲置检测误休眠，或被固定超时强杀。
2. 沙箱崩溃/重启失联后，定时任务永远停留在 `running`，阻塞所有后续调度。
3. 后台对账器误触发 `EnsureRunning`，把已休眠沙箱反复拉起导致空转计费。
4. 控制面滚动重启导致 MCP 工具上报丢失后，运行状态无法收敛或结果摘要丢失。
5. `auto_archive` 误将失败运行归档隐藏，或对处于 `recovery_required`/`deleted` 状态的沙箱违规发起唤醒。
6. 上一轮尚未结束时新一轮抢占覆盖正在执行的运行。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| 长时运行无固定上限保活 + 15 分钟心跳失联判定 + 可选 `maxDurationSeconds` 上限（`EvaluateRunHealth`） | `components/control-plane/internal/bot/chat/schedule_policy.go` | `components/control-plane/internal/bot/chat/schedule_backend_test.go` (`TestScheduleReconcilerLongRunning24hCrashReclaimAndMcpFallback`, `TestScheduleBackendLeanInvariantsAndWakeSafety`) |
| 沙箱状态唤醒分流（`ClassifySandboxWakeDecision`：仅唤醒 `hibernated`/`stopped`，拒绝 `recovery_required`/`deleted`） | `components/control-plane/internal/bot/chat/schedule_policy.go`、`schedule_poller.go` | `schedule_backend_test.go` (`TestScheduleBackendLeanInvariantsAndWakeSafety`) |
| 唤醒快速交接与失败收敛（Fast Path A/B） | `components/control-plane/internal/bot/chat/sandbox_wake_worker.go` | `schedule_backend_test.go` (`TestScheduleOnceUntilAndWorkspaceActionModeLimit`) |
| 只读后台对账器（只调 `GetStatus`，绝不触发唤醒；MCP 丢失时拉取最后一条助手消息兜底） | `components/control-plane/internal/bot/chat/schedule_reconciler.go` | `schedule_backend_test.go` (`TestScheduleReconcilerLongRunning24hCrashReclaimAndMcpFallback`) |
| 失败运行永不自动归档且拒绝手动归档（`ReconcileRunOutcome`、`ArchiveRun`） | `components/control-plane/internal/bot/chat/schedule_policy.go`、`schedule_store_triage.go`、`schedule_store_postgres_triage.go` | `schedule_backend_test.go` (`TestScheduleReconcilerLongRunning24hCrashReclaimAndMcpFallback`, `TestScheduleBackendLeanInvariantsAndWakeSafety`) |
| 工作区安全权限上限约束（`EffectiveScheduleActionMode`）与已读单调性（`MarkTriageRead`） | `components/control-plane/internal/bot/chat/schedule_policy.go`、`schedule_poller.go` | `schedule_backend_test.go` (`TestScheduleOnceUntilAndWorkspaceActionModeLimit`, `TestScheduleBackendLeanInvariantsAndWakeSafety`) |
| 内置 MCP 工具权限与二次确认边界（`skybot_schedule__v1`、`skybot_schedule_report__v1`） | `components/control-plane/internal/bot/chat/schedule_mcp_tools.go`、`local_native.go` | `schedule_backend_test.go` (`TestSkybotScheduleMCPToolsCreateConfirmDeleteAndReport`) |

## 范围、边界与未证明部分

- **TLC 有限界**：在 `MaxRuns = 2`、`MaxRunTicks = 3`、`HeartbeatTimeout = 2` 上完成全状态空间检验（6 条安全不变式 + 3 条强公平性活性时序性质），8 个负面变异体全部捕获反例。
- **Lean 4 无界证明**：在任意 `Nat` 运行时长（含 24h/48h+）上完成 11 条定理证明，0 `sorry`、0 自定义 axiom，2 个反例变异体均被拦截。
- **未覆盖范围**：
  - 真实 PostgreSQL 并发事务锁与真实 Kubernetes Pod 重启路径受限于本机无 Docker/Postgres/K8s 环境，需要在带数据库与沙箱集群环境补充集成回归。

## 复跑命令

```bash
# 复跑 TLA+/TLC 与全部 8 个负面变异体
python3 scripts/formal/scripts/run_tlc.py \
  docs/verification/skybot-schedule-backend/SkyBotScheduleBackend.tla \
  docs/verification/skybot-schedule-backend/SkyBotScheduleBackend.cfg \
  --mutants-dir docs/verification/skybot-schedule-backend/mutants \
  --chart-out docs/verification/skybot-schedule-backend/chart.mmd \
  --report-out docs/verification/skybot-schedule-backend/tlc_report.md \
  --json-out docs/verification/skybot-schedule-backend/tlc_results.json

# 复跑 Lean 4 定理证明与反例
python3 scripts/formal/scripts/run_lean.py \
  docs/verification/skybot-schedule-backend/ScheduleBackendAlgebra.lean \
  --mutants-dir docs/verification/skybot-schedule-backend/lean_mutants \
  --chart-out docs/verification/skybot-schedule-backend/lemmas.mmd \
  --report-out docs/verification/skybot-schedule-backend/lean_report.md \
  --json-out docs/verification/skybot-schedule-backend/lean_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `d24482d6e21d78824d21f9bfc96b1ff5dd048ce8`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。

### 2026-12-19 平台 IM 渠道定时任务交互与终态主动推送增量复验

本次仅调整 `skybot_schedule__v1` 在 IM 渠道的交互确认方式（直用 `ask_user` 确认卡片并即刻调用 `Create`/`Update`）以及运行终态收敛后在事务外触发异步通知回调（不改变抢占、休眠唤醒、对账与 `auto_archive` 状态迁移不变量）。已复跑本目录 TLA+/TLC 模型及全部 8 个负面变异体通过（`states=8604 distinct=3416 depth=18 mutants=8/8`）；本机未安装 `lean`，`run_lean.py` 本次未验证。上列 `sync_commit` 为工作区改动基准提交，实际复验文件以 `manifest.json` 中 SHA-256 为准。
