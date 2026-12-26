# SkyBot 云端定时任务生命周期与调度策略验证

本目录保存 SkyBot 个人云端定时任务（v1）的 TLA+/TLC 并发状态机模型检验与 Lean 4 调度策略定理证明。

## 为什么做这组验证

定时任务跑在多副本控制面上，且同时跨 PostgreSQL 控制面、个人云端沙箱和 Mem0 长期记忆，最容易出以下并发与边界事故：
1. 多副本 Poller 同时抢到同一条到期任务，重复触发两轮执行。
2. 上一轮还在跑（`in_flight`）时下一次定时又到点，发生重叠执行。
3. 控制面重启或沙箱休眠恢复后漏跑几十次，一次性补跑雪崩。
4. 用户刚改完 Cron 或暂停任务，之前认领的旧 `generation` 任务仍被发出。
5. 个人订阅被撤销后静默回退到平台 API Key 扣费。
6. 定时巡检默认写入 Mem0，污染用户的长期个人记忆。
7. 只读工作目录保留策略在自动清理时误删带有本地未提交修改的目录。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| 最小间隔（订阅 900s / API Key 60s）、宽限下限（60s）、幂等键单射、有界补跑折叠 | `components/control-plane/internal/bot/chat/schedule_policy.go` | `components/control-plane/internal/bot/chat/schedule_test.go` (`TestSchedulePolicyValidationAndLeanInvariants`, `FuzzSchedulePolicyAndCron`) |
| `FOR UPDATE SKIP LOCKED` 短事务认领 + `EXISTS` 在途防重叠 + 漏跑合并 | `components/control-plane/internal/bot/chat/schedule_store_postgres.go`、`schedule_store.go` | `schedule_test.go` (`TestScheduleCatchUpCollapseSkipRunningAndDoubleReplicaClaim`, `BenchmarkScheduleClaimDue1000`) |
| 过时代次丢弃（`skipped_stale`）、鉴权撤销显式失败（`schedule.auth_revoked`）、不回退平台计费 | `components/control-plane/internal/bot/chat/schedule_poller.go` | `schedule_test.go` (`TestSchedulePollerStaleGenerationRevokedAuthAndMem0Suppression`) |
| 默认关闭 Mem0 记忆写入（`suppress_memory_capture`） | `components/control-plane/internal/bot/chat/migrations/052_skybot_schedules.sql`、`memory_repository.go`、`postgres_repository.go` | `schedule_test.go` (`TestSuppressMemoryCaptureSkipsOutboxOnComplete`) |
| 只读工作目录保留 GC（存在本地修改绝不自动删除） | `components/agent-runner/internal/workdir/project/thread_workspace_retention.go` | `components/agent-runner/internal/workdir/project/thread_workspace_retention_test.go` |
| HTTP 路由、个人云端边界与 Console 独立页 | `components/control-plane/internal/bootstrap/skybot/schedules.go`、`components/console/web/src/pages/skybot-schedules-page.tsx`、`components/console/web/src/components/skybot-schedule-detail-panel.tsx` | `skybot_schedules_test.go`、`skybot-schedules-page.test.tsx`、`skybot-schedule-inline-card.test.tsx` |

> 休眠沙箱唤醒、24 小时以上长时运行保活、15 分钟失联回收、控制面滚动重启兜底对账及收件箱投影的形式化验证见 [skybot-schedule-backend](../skybot-schedule-backend/README.md)。

## 范围、边界与未证明部分

- **TLC 有限界**：2 个控制面 Poller 副本 + 最大代次 `MaxGen = 2` + 时钟上界 `MaxTick = 3` + 2 个工作目录槽位，共探索 1,353 状态 / 462 去重状态 / 深度 23，8 个负面变异体全部报反例。
- **Lean 4 证明**：证明了 7 条无界纯规则定理（无自定义 axiom、无 `sorry`，2 个反例均被拦截）。
- **未覆盖范围**：
  - 模型假定数据库满足 PostgreSQL `READ COMMITTED` 行锁语义（`FOR UPDATE SKIP LOCKED`）；真实 PostgreSQL 集成测试因本机未安装 Postgres 与 Docker 守护进程未运行，需要在带数据库环境补充回归。

## 复跑命令

```bash
# 复跑 TLA+/TLC 与全部 8 个变异体
python3 scripts/formal/scripts/run_tlc.py \
  tests/formal/skybot-schedule-lifecycle/SkyBotScheduleLifecycle.tla \
  tests/formal/skybot-schedule-lifecycle/SkyBotScheduleLifecycle.cfg \
  --mutants-dir tests/formal/skybot-schedule-lifecycle/mutants \
  --chart-out tests/formal/skybot-schedule-lifecycle/chart.mmd \
  --report-out tests/formal/skybot-schedule-lifecycle/tlc_report.md \
  --json-out tests/formal/skybot-schedule-lifecycle/tlc_results.json

# 复跑 Lean 4 证明与反例
python3 scripts/formal/scripts/run_lean.py \
  tests/formal/skybot-schedule-lifecycle/SchedulePolicyAlgebra.lean \
  --mutants-dir tests/formal/skybot-schedule-lifecycle/lean_mutants \
  --chart-out tests/formal/skybot-schedule-lifecycle/lemmas.mmd \
  --report-out tests/formal/skybot-schedule-lifecycle/lean_report.md \
  --json-out tests/formal/skybot-schedule-lifecycle/lean_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `21115a0d97e62b4a32ad6ccab08337d8958a96b3`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。

### 2026-12-20 定时任务结果分拣收口至全局收件箱增量复验

本次仅调整前端 `skybot-schedules-page.tsx` 与 `skybot-schedule-detail-panel.tsx`（移除页内重复的收件箱页签、将 `?view=triage` 重定向到全局收件箱并联动顶栏未读缓存失效），不改变控制面调度策略、认领锁或运行生命周期。已复跑本目录 TLA+/TLC 模型及全部 8 个负面变异体通过（`states=1353 distinct=462 depth=23 mutants=8/8`）；本机未安装 `lean`（`SchedulePolicyAlgebra.lean` 未改动），`run_lean.py` 本次未验证。

### 2026-12-26 页头按钮尺寸对齐增量同步

`21115a0d97e6` 仅将 `skybot-schedules-page.tsx` 页头创建按钮由 `size="sm"`（`size-3.5` 图标）对齐为默认尺寸（`size-4` 图标）以与 `新手引导` 等按钮保持一致，不涉及任何状态机或调度策略变更。
