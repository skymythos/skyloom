# `execution/managed` DomainSession 多轮热/冷挂起与并发审批 CAS 验证

本目录保存 `DomainSession` 多轮会话生命周期（`Queued -> Running -> IdleWarm -> IdleCold -> Running` 与 `WaitingApproval -> CAS Resume`）及 `writer_epoch` / `wait_revision` 双重隔离的 TLA+/TLC 模型检验产物。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| `NoStaleCleanupKillsActiveOrWarmSandbox`（滞后清理不误杀活跃或 `idle_warm` 热沙盒） | `components/control-plane/internal/execution/managed/orchestrator_session.go`、`orchestrator_exec.go`（`cleanupRunSandbox`） | `session_lifecycle_test.go`（`TestSessionStaleCleanupDoesNotKillWarmSandbox`） |
| `ColdOrApprovalHasSnapshotAnchor`（`idle_warm` 降冷前要求已验证快照，绝不进入无锚点 `idle_cold`） | `components/control-plane/internal/execution/managed/orchestrator_session.go`（`DemoteExpiredIdleWarm`） | `session_lifecycle_test.go`（`TestDemoteExpiredIdleWarmSnapshotFailureRetainsSession`） |
| `SnapshotFailurePreservesWarmSession`（持久工作区降冷失败时保留热会话和沙箱） | `orchestrator_session.go` 的 `handleWarmSnapshotFailure` | `TestWarmSnapshotRetryFencesStaleRecords` 与 `TestWarmSnapshotRetryAllowsLaterDemotions` |
| `AtMostOneApprovalWinner`（并发审批 `wait_revision` CAS 仅允许唯一胜者唤醒） | `components/control-plane/internal/execution/managed/{postgres,memory}_store_session.go`（`ResolveToolApproval`） | `session_lifecycle_test.go`（`TestResolveToolApprovalConcurrentCAS`） |
| `ApprovalBlocksNewUserTurn`（审批等待态拒绝普通新 Turn 直接覆盖唤醒） | `components/control-plane/internal/execution/managed/{postgres,memory}_store_session.go`（`AppendSessionTurn`） | `session_lifecycle_test.go`（`TestAppendSessionTurnRejectedWhileApprovalPending`） |

## 范围与边界

- **TLC 有界规模**：`dbEpoch ∈ 0..3`、`waitRevision ∈ 0..3`、`approvalWinners ∈ 0..2`，实测 `states=126 distinct=73 depth=11`，5 条安全不变式 0 违例，4/4 组负面突变体（`discard_on_snapshot_failure`、`stale_cleanup_kills_warm`、`duplicate_approval_wakeup`、`cold_without_snapshot`）均精准触发对应不变式违例。
- **未覆盖范围**：PostgreSQL `FOR UPDATE SKIP LOCKED` 与 JSONB 行锁语义由 Go `-race` 与 `postgres_session_test.go` 验证；MCP 策略门禁（`Allow`/`Ask`/`Deny`）由 `mcp_policy_test.go` 验证。
- **基线来源**：基于 `origin/main`（`71962bf92`）构建并在 `feat/autopilot-managed-session-kernel` 首提交前完成实测；后续修改被覆盖文件时以新提交 SHA 对比 `git diff <sync_commit>..HEAD`。

## 复跑命令

```bash
python3 scripts/formal/scripts/run_tlc.py \
  docs/verification/managed-session-lifecycle/ManagedSessionLifecycle.tla \
  docs/verification/managed-session-lifecycle/ManagedSessionLifecycle.cfg \
  --mutants-dir docs/verification/managed-session-lifecycle/mutants \
  --chart-out docs/verification/managed-session-lifecycle/chart.mmd \
  --report-out docs/verification/managed-session-lifecycle/report.md \
  --json-out docs/verification/managed-session-lifecycle/results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `d24482d6e21d78824d21f9bfc96b1ff5dd048ce8`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。

### 2026-12-12 工作区复验

新增会话、首条消息和运行的事务受理测试。会话冷却比较等待修订、写入者和沙箱代次。明确设置 Git 的托管会话在发布删除记录前校验提交、归档与检出属性。快照失败时按原等待修订延期重试。以上增量以实现测试验证。已复跑本目录原有模型及全部变异体，未扩展模型的证明范围。上列提交为本地变更的父版本，实际复验的文件以清单中 SHA-256 为准。

### 2026-12-13 持久工作区失败恢复

模型针对已配置持久工作区的会话。失败延期提升等待修订，并保留原快照、活动沙箱与会话等待状态。新增变异体模拟旧实现的失败终止与销毁，必须被保温不变式拦截。此处只验证有界状态转换。对象回读、损坏修复、取消竞争、延期队列公平性由 Go 测试覆盖，实际远程沙箱能否续租取决于供应商。

- `TestWarmSessionResumeRequiresOriginalSandbox` 覆盖续租后实例丢失、实例不匹配与查询故障。先前回合已完成且仍绑定沙箱时，无法确认原实例将转入待核对。
- `TestColdSessionRetriesManifestReadAfterTakeover` 覆盖冷恢复时读取清单中断。新写入者接管后只执行一次待处理回合。文件缺失或损坏由 `TestColdSessionSeparatesFileReadErrorsFromCorruption` 验证。
- `TestWarmSnapshotSweepBoundsSlowReads` 用虚拟时钟验证单次超时、延期、续租与整轮预算。模型没有验证真实对象存储速度或多副本下的调度公平性。

### 2026-12-13 MCP 单次授权复验

审批结算仍按等待修订执行 CAS，成功时将会话重新入队。复跑原模型及四个变异体，结果与现有报告一致。`AtMostOneApprovalWinner` 只验证同一等待修订最多唤醒一次。模型未覆盖 ACP 确认、参数摘要匹配或 Gateway 并发消费单次授权的原子性。
