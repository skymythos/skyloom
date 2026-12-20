# AGY 订阅接入隔离与合规验证

本目录保存 Antigravity（AGY）个人订阅第一阶段（原生 CLI 终端 + 隔离 OAuth 回调 + SaaS 拓扑禁用）的 TLA+/TLC 模型检验与 Lean 4 纯规则证明。

## 为什么做这组验证

个人订阅接入容易踩三类坑：
1. 在 SaaS 多租户环境下误放开消费级 Google/AGY 订阅。
2. 子进程继承了平台 `GEMINI_API_KEY`、`GOOGLE_API_KEY` 或网关地址，表面用个人订阅、实际走平台计费。
3. 授权回调未核对 `state`、登录/登出与在途对话并发争用凭据目录，或连接失效后静默回退到平台模型。

## 模型与代码对应关系

| 模型元素 / 约束 | 实际代码位置 | 对应测试 |
| --- | --- | --- |
| 拓扑门禁（禁止 SaaS 启用消费级 AGY） | `components/control-plane/internal/bootstrap/skybot/subscriptions.go` (`AGYConsumerSubscriptionAllowed`) | `components/control-plane/internal/bootstrap/application/skybot_subscriptions_test.go` |
| 隔离环境变量与 `0700` 目录（清除 `GEMINI_API_KEY` 等） | `components/agent-runner/internal/sandboxsubscription/agy.go` (`IsolatedEnvironment`, `Command`) | `components/agent-runner/internal/sandboxsubscription/agy_test.go` |
| 官方 Google OAuth 地址与回环回调校验（常时间 `state` 比对） | `contracts/agentbot/v1/subscription.go`、`components/agent-runner/internal/sandboxsubscription/agy.go`、`components/console/web/src/lib/skybot-subscriptions.ts` | `contracts/agentbot/v1/subscription_url_test.go`、`agy_test.go`、`skybot-subscription-dialog.test.tsx` |
| 仅允许本人个人主会话/云端项目主会话，拒绝群聊/子 Thread/本机 | `components/control-plane/internal/bot/chat/sandbox_subscription.go`、`components/agent-runner/internal/bootstrap/development/subscriptions.go` | `sandbox_subscription_test.go`、`subscriptions_test.go` |
| 独立原生 PTY 通道 `/terminal/agy/ws` | `components/agent-runner/internal/bootstrap/development/native_terminal.go`、`components/console/web/src/components/native-terminal-drawer.tsx` | `native_terminal_test.go`、`native-terminal-drawer.test.tsx`、`workspace-chat-page.test.tsx` |
| 失效/变更显式报错、不静默回退平台计费 | `components/control-plane/internal/bot/chat/sandbox_wake_intake.go`、`sandbox_wake_worker.go` | `sandbox_subscription_test.go` |

## 范围、边界与未证明部分

- **TLC 有限界**：单用户 + 2 个拓扑模式（`self_hosted` / `saas`）+ 2 个会话作用域（个人 / 群聊）+ 凭据版本上限 `MaxRev = 2`，共探索 54 状态 / 22 去重状态 / 深度 10，7 个负面变异体全部报反例。
- **Lean 4 证明**：证明了 4 条无界纯规则定理（无自定义 axiom、无 `sorry`，2 个反例均被拦截）。
- **未覆盖范围**：
  - 本机无 `agy` CLI 且无 Docker 守护进程，**Phase 0 无头 Linux 容器探针（`probe-agy-headless.sh`）尚未实跑**。
  - 因此当前只交付第一阶段（隔离终端 + 回调登录 + SaaS 禁用）；第二阶段（`agy acp` 托管会话）在 Gate 0 于真实 Linux 容器跑通前不启用。

## 复跑命令

```bash
# 复跑 TLA+/TLC 与全部 7 个变异体
python3 scripts/formal/scripts/run_tlc.py \
  docs/verification/agy-subscription-compliance/AGYSubscriptionCompliance.tla \
  docs/verification/agy-subscription-compliance/AGYSubscriptionCompliance.cfg \
  --mutants-dir docs/verification/agy-subscription-compliance/mutants \
  --chart-out docs/verification/agy-subscription-compliance/chart.mmd \
  --report-out docs/verification/agy-subscription-compliance/tlc_report.md \
  --json-out docs/verification/agy-subscription-compliance/tlc_results.json

# 复跑 Lean 4 证明与反例
python3 scripts/formal/scripts/run_lean.py \
  docs/verification/agy-subscription-compliance/AGYComplianceAlgebra.lean \
  --mutants-dir docs/verification/agy-subscription-compliance/lean_mutants \
  --chart-out docs/verification/agy-subscription-compliance/lemmas.mmd \
  --report-out docs/verification/agy-subscription-compliance/lean_report.md \
  --json-out docs/verification/agy-subscription-compliance/lean_results.json

# 在目标 Linux 沙箱镜像内运行 Phase 0 探针
bash docs/verification/agy-subscription-compliance/probe-agy-headless.sh
```

## 同步基线（sync_commit）

- `sync_commit`: `1b3917d93f4eb82789f1f6b935e5a5add7820643`
- 受保护源码与指纹校验清单见同目录 `manifest.json`，由 `python3 scripts/quality/check_formal_sync.py check` 在推送前强制核对。
