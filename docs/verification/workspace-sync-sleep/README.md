# 本地 NVMe + S3 增量同步与二级休眠生命周期验证（T2）

本目录保存 `libraries/sandbox/workspacesync` 的短空闲 Pause / 无 Pause 降级 / 长空闲与升镜像销毁重建、暖池只领不还、`EnvironmentGeneration` 全程不变以及 `SandboxIncarnation` 防僵尸双挂围栏的 TLA+/TLC 模型检验产物（对应 Route A Phase A3）。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| 二级休眠决策与镜像升级强制终态同步销毁 | `libraries/sandbox/workspacesync/sleep.go`（`EvaluateSleep`、`ApplySleepTransition`） | `workspacesync_test.go`（`TestTieredSleepAndCheckpointPruningInvariants`） |
| 唤醒保持 `EnvironmentGeneration` 不变、递增 `SandboxIncarnation` 并围栏旧化身写入 | `libraries/sandbox/workspacesync/sleep.go`、`libraries/sandbox/workspacesync/sync.go` | `workspacesync_test.go` |

## 复跑命令

```bash
python3 scripts/formal/scripts/run_tlc.py \
  docs/verification/workspace-sync-sleep/WorkspaceSyncAndSleep.tla \
  docs/verification/workspace-sync-sleep/WorkspaceSyncAndSleep.cfg \
  --mutants-dir docs/verification/workspace-sync-sleep/mutants \
  --chart-out docs/verification/workspace-sync-sleep/chart.mmd \
  --report-out docs/verification/workspace-sync-sleep/tlc_report.md \
  --json-out docs/verification/workspace-sync-sleep/tlc_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `d24482d6e21d78824d21f9bfc96b1ff5dd048ce8`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。

### 2026-12-12 工作区复验

托管会话以持久记录中的版本和摘要为恢复依据，早期清单仍可按原路径读取。带 Git 基线的清单保存删除路径，历史版本保留其工作目录和读取方式。以上增量以实现测试验证。已复跑本目录原有模型及全部变异体，未扩展模型的证明范围。上列提交为本地变更的父版本，实际复验的文件以清单中 SHA-256 为准。
