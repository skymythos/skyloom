---
type: Architecture Decision
title: Backend TDD 需求到 MR 治理交付合同
description: 定义 Backend TDD 从需求冻结到受控 PR 或 MR 交付的治理合同。
tags:
- architecture
- tdd
- flow
- requirement
- artifact
- recovery
- approval
- git
status: draft
links:
- agent-execution-manifest-yaml
- console-workspace-experience
- enterprise-identity-document-connectors
- runtime-snapshot-restore-stage-resume
- sandbox-local-dag-runtime
- system-workflow-yaml-import
updated: 2026-09-12
evidence_count: 12
---

# Backend TDD 需求到 MR 治理交付合同

## 决策

`backend-tdd@2.0.0` 是单 Repository、单目标分支、单 PR/MR 的后台研发 Flow。它不覆盖 `backend-tdd@1.3.0`，也不改变历史 Task。只有本文定义的需求正文冻结、结构化 Artifact Gate、语义返工、可选技术方案审批和交付 WorkNode 受控发布能力全部交付并验证后，2.0 才能进入可选目录。

Flow 的 Agent DAG 固定为：

```text
requirements -> technical-design -> implement -> review -> backend-e2e -> delivery
                                    ^          |                         |-- Runner 受控创建 PR/MR
                                    +--rework--+                         +-- 输出真实 MR 结果
```

`implement` 是唯一 `promoteChanges=true` 的 WorkNode。远端 PR/MR 创建是 `delivery` WorkNode 的 Runner 受控完成步骤，不是 Task 完成后的外部补偿操作。所有 Git Credential 只存在于 Runner 的瞬时调用边界；Agent、Prompt、Manifest、Artifact、事件与日志不得获得凭据。

## Requirement Snapshot

Task 创建参数只表达 `RequirementSourceIntent`。每个 Task 必须有且仅有一份 `primary`，可以有多份 `supplemental`。Control Plane 在 Preflight、Sandbox 创建之前调用来源专用 Resolver，读取并规范化正文，生成不可变、内容寻址的 `RequirementSnapshot`：

- Snapshot 绑定 `workspaceId + taskId + frozenAt`，Manifest 只携带 `snapshotId + sha256 + task-local path` 与来源 provenance，不嵌入正文或 Secret；
- 开发环境使用文件系统 Adapter，生产使用独立 S3-compatible prefix；Catalog 与 Blob 均按 digest 校验；
- 最多 12 份、单份正文 256 KiB、总正文 1 MiB；首版接受 Markdown、纯文本与可信提取后的 Markdown；
- 每个 required source 必须成功读取、非空、媒体类型允许、大小合法并完成写后回读校验；否则失败在 `freezing`，不创建 Sandbox；
- URL-only、title-only、正文读取失败后的降级执行均被禁止；Retry、Restart、Resume 与 Restore 继续使用同一 Snapshot，不重新读取远端 latest；
- Runner 启动时使用仅允许读取 Requirement Snapshot prefix 的服务端凭据下载 Snapshot，校验 catalog 与每个文件的 size/SHA-256，再物化为只读目录；凭据只从进程环境读取，不进入 Task、Manifest、日志或 Prompt。生产部署必须通过 IAM/挂载配置落实 Control Plane 写权限与 Runner 前缀只读权限；当前实现没有把长期凭据伪装为 task-scoped 短期租约。

Task Context UI 必须区分来源 URI 与 Agent 实际消费的冻结副本，展示 Snapshot digest、捕获时间和每份正文 digest。启用但尚无真实 Resolver 或授权的来源必须在 Preflight 明确失败，不能冒充正文已经读取。企业内容凭据仍遵循 [企业身份与文档连接器边界](/technical/adr/enterprise-identity-document-connectors.md) 的 Broker/Grant 权限边界。

## Stage 与 Artifact Contract

每个 Stage 的 `result.md` 仍是用户可见 Summary；业务交接同时输出 Markdown 和机器可判定 JSON。Markdown 不参与调度。JSON 共享以下信封：

- `schemaVersion`、`taskId`、`stageId`、`attempt`、`generatedAt`；
- `inputDigests` 精确绑定本 Attempt 消费的 Requirement Snapshot 与上游 Artifact；
- verdict 类 Artifact 另含 `decision`、blocking findings 与合法 `targetStageId`。

| Stage | 人读 Artifact | 机器 Artifact 与 Gate |
|---|---|---|
| `requirements` | `requirements-analysis.md`、`test-strategy.md` | `requirements-contract.json`；主需求可读、验收标准非空、P0/P1 冲突已解决 |
| `technical-design` | `technical-design.md` | `technical-design.json`；边界、兼容/安全/迁移、文件级计划与 AC-to-test 映射完整 |
| `implement` | `change-summary.md`、`tdd-evidence.md` | `change-set.json`、`tdd-evidence.json`；真实 RED/GREEN/REFACTOR、revision 与 AC 覆盖一致 |
| `review` | `review.md` | `review-verdict.json`；独立审查并输出 `pass/rework/fail` |
| `backend-e2e` | `backend-e2e-evidence.md` | `backend-e2e-verdict.json`；仓库完整门禁与公共接口/业务链 E2E 均通过 |
| `delivery` | `delivery-summary.md` | `mr-publication.json`；标题、正文、最终 revision、Gate digest 与 `publicationReady` 一致 |

Flow Invocation 继续拥有 DAG 和 Input/Output 绑定，并以向后兼容的 Output Contract 描述 `mediaType + schemaRef + schemaDigest + gateKind + required`。Manifest 冻结完整合同；Runner 必须在常规路径、非空和摘要校验之后执行严格 JSON 解码、Schema 校验、信封绑定及 Verdict 语义校验。Schema 未知字段、digest 不符、非法目标或决策与 findings 冲突均失败关闭。

## Review、E2E 与语义返工

Review finding 的阻断规则为：Critical/High 始终阻断；Medium 在违反验收、安全、兼容性或显式 `blocking=true` 时阻断；Low 仅为建议。存在未解决阻断项时 `decision=pass` 非法。

`rework` 只能指向本 Verdict 实际消费 Artifact 的合法生产 Stage：方案缺陷回到 `technical-design`，代码或测试缺陷回到 `implement`。Runner 在冻结 Verdict 后、调度下游前创建持久化 `ReworkIntent`，由统一 Transition Coordinator 以 expected generation CAS 完成：

- 新建 Execution Generation；目标与实际消费其 Artifact/代码 Revision 的下游闭包重新 pending；
- 已有执行证据的 Attempt 归档为 `superseded`，未开始 Stage 不制造虚假历史 Attempt；
- Verdict、Artifact、Session、Git Revision 与 Recovery Journal 追加式保存；
- `sourceStageId + sourceAttempt + verdictSHA256` 是幂等键；自动 Rework 与人工 Resume 竞争时只允许一个 Generation 转换成功。

每个目标最多两次语义返工，Task 总计最多四次；`maxAttemptsPerStage` 至少允许初始 Attempt 加两次返工。超过任一上限、非法目标或持久化转换失败时 Task 失败，不执行后续 Stage，不发布 PR/MR。人工 Resume、语义 Rework 与审批要求修改复用同一个深 Transition 模块，但保留不同 intent kind 和计数语义；Resume 的既有证据规则见 [Runtime Snapshot、Restore 与 Stage Resume](/technical/adr/runtime-snapshot-restore-stage-resume.md)。

## 技术方案完成审批

技术方案确认使用冻结的 `completionApproval`，不复用 Attempt 内普通 `interaction.approval`。默认 `required=false`；Task 显式开启后，`technical-design` Artifact 先完成并冻结，Stage 保持 completed，Task 进入 paused，`implement` 保持 pending。

`PendingApproval` 绑定 `approvalId + stageId + attempt + generation + artifact SHA-256 + requestedAt + expiresAt`，持久化到 Runner SQLite，并投影到 Control Plane/Console。决策为：

- `approve`：同一 Generation 解除门禁并继续，已批准 Attempt 不 supersede；
- `request_changes`：带不可变反馈对 `technical-design` 发起语义返工，新 Generation/New Attempt 重新产出并再次审批；
- `reject`：Task 失败关闭；
- 24 小时超时：执行 `fail-task`，禁止静默自动批准。

审批命令必须同时校验 expected generation 与 expected artifact digest，并经过持久化 command inbox 幂等处理。Runner 重启、Runtime Snapshot 与 Restore 后必须恢复 paused execution、deadline 与 PendingApproval；旧 Generation 或旧 Artifact 的决定被拒绝。

## Delivery WorkNode PR/MR 发布

`delivery` WorkNode 在 Agent 产出完成后进入 Runner 受控完成步骤。Runner 只在当前 Generation 的上游 WorkNode 已完成、required Artifact 与 Schema Gate 全部通过、Review/E2E 均为 pass、没有 pending transition/approval、`mr-publication.json.publicationReady=true` 且其中 revision 等于最终工作树 revision 时发布。

Publisher 使用已经校验的 `mr-publication.json` 标题与正文，创建 Ready for review 的 PR/MR；空 diff、发布失败或远端响应不完整使该 WorkNode 与 Task 失败。重试按 Task 标记幂等解析同一请求。成功后把 provider、branch、number 与完整 URL 同时写入 `delivery` WorkNode 的结果和 Task 级 Repository 交付投影，之后该 WorkNode 才对外成为 completed。Console 直接在 WorkNode 输出区描述并链接真实 MR，不提供 Task 完成后的“创建 PR/MR”补偿按钮。

## 版本与验收

目标不可变 Release：

- `backend-requirement-analysis@2.0.0`
- `backend-technical-design@2.0.0`
- `backend-tdd-implementation@2.0.0`
- `backend-independent-review@2.0.0`
- `backend-e2e-verification@2.0.0`
- `backend-delivery@2.0.0`
- `backend-tdd@2.0.0`

验证必须覆盖 Task Preflight、Manifest/Runner Start、WorkNode Context、Output Contract/Schema Gate、Rework/Approval 重启恢复、delivery WorkNode Publisher 与真实需求到 MR 纵向 E2E。单元测试、构建或基础设施 smoke 不得冒充登录态业务 E2E；证据分层继续遵循现有质量策略。

## 证据

- `components/control-plane/internal/bot/task/orchestration/runner_v1.go`
- `components/control-plane/internal/bot/task/orchestration/manager.go`
- `contracts/execution/manifest/v1alpha1/model.go`
- `components/agent-runner/internal/contract/start.go`
- `components/agent-runner/internal/execution/dag/runner.go`
- `components/agent-runner/internal/execution/supervisor/manager.go`
- `components/agent-runner/internal/execution/supervisor/manifest_materializer.go`
- `components/agent-runner/internal/driver/acp/driver.go`
- `components/agent-runner/internal/execution/state/store.go`
- `components/agent-runner/internal/workdir/git_worktree.go`
- `components/console/web/src/pages/create-task-page.tsx`
- `ai-artifacts/zh-CN/flows/backend-tdd.yaml`

## 相关页面

- [AgentExecutionManifest YAML 合同与完整示例](/technical/adr/agent-execution-manifest-yaml.md)
- [Fusion 桌面工作台体验](/technical/adr/console-workspace-experience.md)
- [企业身份与文档连接器边界](/technical/adr/enterprise-identity-document-connectors.md)
- [Runtime Snapshot、Restore 与 Stage Resume](/technical/adr/runtime-snapshot-restore-stage-resume.md)
- [Sandbox 内 DAG 与 Stage 运行时](/technical/adr/sandbox-local-dag-runtime.md)
- [官方 Flow 与 Stage YAML 导入合同](/technical/adr/system-workflow-yaml-import.md)
