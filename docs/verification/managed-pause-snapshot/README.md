# `execution/managed` 沙盒暂停 / S3 快照与 `writer_epoch` 并发安全验证

本目录保存 `execution/managed` 沙盒暂停、无 Pause 降级 S3 恢复包上传以及旧协程 `defer cleanupRunSandbox` 竞态隔离的 TLA+/TLC 模型检验产物（对应 Route A Phase A1.1）。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| `NoActiveSandboxKilledByStaleCleanup`（旧 `writer_epoch` 协程绝不误杀已唤醒/接管的活沙盒） | `components/control-plane/internal/execution/managed/orchestrator_exec.go`（`cleanupRunSandbox`） | `pause_safety_test.go`（`TestCleanupRunSandboxSkipsStaleWriterEpoch`） |
| 无 Pause 时先以 `writer_epoch` CAS 落库再删旧沙盒 | `components/control-plane/internal/execution/managed/sandbox_exec.go`（`parkSandboxAndPersist`） | `pause_safety_test.go`（`TestParkSandboxAndPersistSkipsDeleteOnCASLoss`） |
| `WaitingHasValidRecovery`（S3 恢复包上传失败绝不吞错进入假等待） | `components/control-plane/internal/execution/managed/node_gate.go`（`uploadResumeBundleIfNeeded`）、`orchestrator_exec.go`（`parkAfterDAGPass`） | `pause_safety_test.go`（`TestUploadResumeBundleFailurePropagatesError`） |

## 范围与边界

- **TLC 有界规模**：`dbEpoch ∈ 1..2`，同时穷举 `pauseSupported ∈ {TRUE, FALSE}` 两种集群能力，共 39 生成状态 / 22 独立状态 / 深度 6，3 条安全不变式 + 1 条活性属性 `ParkingAlwaysResolves` 0 违例，2/2 负面变异体（`skip_epoch_check`、`swallow_snapshot_error`）均精准触发对应不变式违例。
- **未覆盖范围**：真实 S3/COS 网络抖动与 PostgreSQL 行锁语义由 Go `-race` 与数据库集成测试覆盖。

## 复跑命令

```bash
python3 scripts/formal/scripts/run_tlc.py \
  docs/verification/managed-pause-snapshot/ManagedPauseSnapshot.tla \
  docs/verification/managed-pause-snapshot/ManagedPauseSnapshot.cfg \
  --mutants-dir docs/verification/managed-pause-snapshot/mutants \
  --chart-out docs/verification/managed-pause-snapshot/chart.mmd \
  --report-out docs/verification/managed-pause-snapshot/tlc_report.md \
  --json-out docs/verification/managed-pause-snapshot/tlc_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `1b3917d93f4eb82789f1f6b935e5a5add7820643`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。

### 2026-12-12 工作区复验

终态提交后再释放环境。原工作区恢复、过期写入者与退役重试由 Go 和隔离 PostgreSQL 回归覆盖。子任务补偿按当前调用键、尝试与等待修订复核，提交结果不明时保留派发证据。以上增量以实现测试验证。已复跑本目录原有模型及全部变异体，未扩展模型的证明范围。上列提交为本地变更的父版本，实际复验的文件以清单中 SHA-256 为准。

### 2026-12-13 MCP 单次授权复验

本次改动在节点启动和审批恢复时传递单次工具授权。沙箱暂停、快照上传和旧写入者清理的状态转换保持不变。复跑原模型及两个变异体，结果与现有报告一致。工具授权的确认和消费不在此模型的验证范围内。

### 2026-12-20 SecretVault 窄接口解耦复验

本次仅将 `SecretVault` 字段由具体结构体指针解耦为窄接口 `SandboxPlaceholderVault`，沙箱暂停、S3 快照恢复包与 `writer_epoch` 并发清理协议未变。已复跑 TLC 主模型及 2/2 变异体（39 生成状态 / 22 独立状态 / 深度 6），校验全部通过。
