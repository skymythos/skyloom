# 工作区 5 层 S3 租户键隔离、路径防穿越与凭据排除证明（L3）

本目录保存 `libraries/sandbox/workspacesync` 与 `components/control-plane/internal/conversationpg` 的租户键不相交、禁用跨租户 CAS 去重、防 `../` 路径穿越以及 `.ssh` / `skybot-subscriptions` 敏感凭据物理排除的 Lean 4 证明（对应 Route A Phase A2–A3）。

## 模型与代码对应关系

| Lean 4 定理 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| 租户键空间 `ws/<org>/<ws>/<user>/<layer>/<rel>` 严格不相交 | `libraries/sandbox/workspacesync/types.go`（`TenantScope.ObjectKey`） | `workspacesync_test.go`、`pvc_migrator_test.go` |
| 拒绝 `../` 穿越并物理排除 `.ssh/*` 与 `skybot-subscriptions/*` | `libraries/sandbox/workspacesync/types.go`、`pvc_migrator.go`、`conversationpg/personal_creds.go` | `workspacesync_test.go`、`pvc_migrator_test.go`、`conversationpg_test.go` |

## 复跑命令

```bash
python3 scripts/formal/scripts/run_lean.py \
  docs/verification/workspace-path-isolation/WorkspacePathAndTenantIsolation.lean \
  --mutants-dir docs/verification/workspace-path-isolation/mutants \
  --report-out docs/verification/workspace-path-isolation/lean_report.md \
  --json-out docs/verification/workspace-path-isolation/lean_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `1b3917d93f4eb82789f1f6b935e5a5add7820643`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。

### 2026-12-12 工作区复验

托管会话按租户范围保存内容寻址的对象，回读时重新校验清单摘要和文件的作用域。新增跨作用域空清单拒绝和路径重建回归。以上增量以实现测试验证。已复跑本目录原有模型及全部变异体，未扩展模型的证明范围。上列提交为本地变更的父版本，实际复验的文件以清单中 SHA-256 为准。
