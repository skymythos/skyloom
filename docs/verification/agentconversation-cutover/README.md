# 存量 SQLite 对话库停机离线迁回控制面 PG 与多副本行锁验证（T3）

本目录保存 `components/control-plane/internal/conversationpg` 的停机窗口一次性离线迁移（回放 `session.journal` → `Store.Recover()` 收敛 → 拓扑导入 PG + S3 → 校验切流）与多副本活跃轮次互斥行锁的 TLA+/TLC 模型检验产物（对应 Route A Phase A2）。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| 拒绝未回放 `session.journal` 或未收敛活动轮次的离线切流 | `components/control-plane/internal/conversationpg/migrator.go`（`RunCutover`） | `conversationpg_test.go`（`TestMigratorEnforcesT3InvariantsAndIdempotentCutover`） |
| 拓扑外键校验与原子翻切 `ac_cutover_state = 'live'` | `components/control-plane/internal/conversationpg/migrator.go`、`migrations/001_agentconversation_authority.sql` | `conversationpg_test.go` |
| 多副本 `SELECT ... FOR UPDATE` 保证同一会话最多一个活跃轮次 | `components/control-plane/internal/conversationpg/postgres_store.go`（`AdmitTurn`） | `conversationpg_test.go`（`TestMemoryStoreConcurrentTurnAdmissionAndS3LargePayloadOffload`） |

## 复跑命令

```bash
python3 scripts/formal/scripts/run_tlc.py \
  docs/verification/agentconversation-cutover/AgentConversationCutover.tla \
  docs/verification/agentconversation-cutover/AgentConversationCutover.cfg \
  --mutants-dir docs/verification/agentconversation-cutover/mutants \
  --chart-out docs/verification/agentconversation-cutover/chart.mmd \
  --report-out docs/verification/agentconversation-cutover/tlc_report.md \
  --json-out docs/verification/agentconversation-cutover/tlc_results.json
```

## 同步基线（sync_commit）

- `sync_commit`: `1b3917d93f4eb82789f1f6b935e5a5add7820643`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。
