---
type: Architecture Decision
title: 知识质量 OTel、Skill 完成上报与 Hooks V1
description: 设计通过标准 OTLP 将知识检索、使用反馈与异步评估接入 GreptimeDB，并贯通可配置的执行阶段与知识优化闭环。
tags: [knowledge, observability, opentelemetry, greptimedb, hooks, skill]
status: stable
updated: 2026-09-13
sources:
  - resource: ../../../components/control-plane/internal/knowledge/task_access.go
    title: 实时 Recall 与检索证据
  - resource: ../../../contracts/execution/manifest/v1alpha1/model.go
    title: 当前 RuntimeHook 合同
  - resource: ../../../libraries/telemetry/otel.go
    title: 当前 OTel SDK 导出
  - resource: ../../../deploy/observability/collector-greptimedb.yaml
    title: 当前 Collector 分流配置
  - resource: https://docs.greptime.com/user-guide/ingest-data/for-observability/opentelemetry/
    title: GreptimeDB 官方 OTLP 接入规范
  - resource: https://opentelemetry.io/docs/specs/otel/logs/data-model/
    title: OTel 官方日志数据模型
---

# 知识质量 OTel、Skill 完成上报与 Hooks V1

## 状态与设计边界

用户已指定：知识质量数据走标准 OTel 存入 GreptimeDB，Skill 完成时上报，支持事后分析，并设计各 Hooks 阶段的配置。用户随后授权设计并实现，并补充要求 Workflow 单次与跨次执行的知识参与。下方“本轮实施状态”是当前实现权威；其余架构内容保留完整目标，未在状态表中确认的能力仍为后续设计。当前自动执行确定性规则分析，文档修改由维护者通过原有编辑发布流程完成。

目标是回答：知识是否被检索、是否被实际使用、哪里存在问题、如何修改、修改后是否改善。质量分析与任务执行状态独立；遥测可用不等于知识正确。

## 本轮实施状态（2026-09-13）

| 能力 | 已实现范围 | 边界 |
|---|---|---|
| Workflow 参与 | 持久 Task → Run/Flow/version → WorkNode/attempt → evidenceId → report/evaluation；Task 详情知识参与 Tab、Flow 单定义及 Workspace 质量入口 | WorkNode/attempt 由执行端上报并校验属于该 Task，标记 client_context；不是不可伪造的节点身份 |
| 采集与报告 | RecallEvidence 与质量 outbox 同 PostgreSQL 事务；`fusion-knowledge report --file`；Skill 源码 1.2.0 | Agent 报告仅表示自报使用，不能替代执行器结果或人工正确性判断 |
| Hooks | 检索后/错误、Skill 报告接收、WorkNode 完成/错误五阶段；平台 knowledge-quality@1.0.0 Dispatcher | 其他 Runtime 原生阶段不在此次实现范围，不接受任意脚本或假装支持 |
| 策略 | Workspace Admin 的 CAS 策略；任务委托签名携带采集策略；WorkNode Hooks 冻结入 ExecutableFlow | 总采集禁用实时覆盖旧策略；已有 Task 需要新委托/新执行才能获得新增冻结配置 |
| 可靠性 | 控制面 outbox、Collector 持久队列、Runner SQLite Hook outbox；同进程网络恢复及重启回放 | 队列容量/历史窗口有界；丢失或后端故障不伪装为零业务记录 |
| OTel Metrics | 召回率、检索准确率、回答准确率、评估覆盖和检索使用反馈覆盖；比例和分子分母；按 Workspace/Flow/version/评估系列/UTC 小时隔离 | 只有有效人工标注产生 Recall/Accuracy；完整引用支持率及模型 evaluator 尚未实现 |
| 事后分析 | 缺报检测、无结果与使用问题规则事件；人工文档相关集/回答判定；问题与建议面板 | 模型自动评分、独立审批待办状态机、发布后自动复测尚未实现；建议经原有文档维护流程处理 |
| 查询 | 授权 API 优先 GreptimeDB，故障时回退控制面并明确 partial；逐事件比对本地 canonical payload | 非管理员仅看本人执行；所有 KB 重新鉴权；最多 1000 条、时间窗最多 90 天，截断时指标仅代表返回样本 |

使用反馈覆盖的当前分母是“成功检索 evidence 数”，不是 Skill invocation 数；CLI 挂载不代表 Skill 调用。跨小时到达的报告和评估归入原检索小时，事件实际时间不变；同 evidence 同系列复评取最新。标准 OTLP/HTTP protobuf 独立质量日志通道与指标通道支持标准 endpoint/header/disabled 环境语义；配置 grpc 会明确拒绝，不静默使用错误协议。

控制面从最近 30 天、至多 100000 条已投递持久事件恢复 Metrics；超过限制明确报错，不发布截断指标。默认 worker 每 2 秒尝试投递，快照恢复最多每分钟一次。GreptimeDB 当前先共用 `fusion_knowledge_events_v1` 存储检索、报告、规则和评估元数据；没有原查询、知识正文或答案正文写入该表。未来拆 evaluation/content 表仍需独立迁移。

Runtime 的实际文件与服务入口：

- [质量事件及指标](../../../libraries/knowledgequality/model.go)、[OTLP exporter](../../../libraries/knowledgequality/exporter.go)、[质量聚合](../../../libraries/knowledgequality/summarize.go)。
- [知识质量领域服务](../../../components/control-plane/internal/knowledge/quality.go)、[事务与 outbox](../../../components/control-plane/internal/knowledge/quality_repository.go)、[HTTP 查询/命令](../../../components/control-plane/internal/transport/httpapi/knowledge/quality.go)。
- [知识质量面板](../../../components/console/web/src/components/knowledge-quality-panel.tsx)、[OpenAPI](../../../api/openapi/paths/knowledge-quality.yaml)。

### 实施验证

- Go：knowledge、HTTP knowledge、orchestration、control-plane command、fusion-knowledge CLI、Manifest、agent-runner 全模块和 knowledgequality/telemetry 通过。
- 隔离 PostgreSQL 16：Migrate 幂等、Recall 与 event 原子回滚、outbox 重启恢复、已投递快照边界和 Policy CAS 通过。
- 隔离 PostgreSQL 16 + Collector 0.158.0 + GreptimeDB v1.1.4：测试 LightRAG backend 的真实 Recall 服务调用 → PG → report 重试 → 跨小时人工评估 → OTLP → SQL → service.Quality 整链通过；retrieval/report/evaluation 各一份，正确率与覆盖率正确。测试 backend 不是外部真实知识内容质量评测。
- Console：共享合同、相关页面测试、类型检查与 production build；独立 fixture 浏览器在 390/768/1024/1440 无横向滚动，验证 Task/Flow 证据、评估和策略保存。浏览器 fixture 不等于真实登录部署业务 E2E。
- 未提交、推送或部署；运行中的旧环境尚未获得这些变更。更完整的模型评分/治理/复测按下方目标继续演进，不将其列为本轮已完成。

## 实施前基线与接入点

| 已核对源码 | 已有能力 | V1 接入点或缺口 |
|---|---|---|
| `knowledge/task_access.go:167,249-257` | 每次 Recall 实时授权；保存命中证据并返回 evidenceId | 补检索前后事件、失败分类、Run/Turn 关联、质量事件 outbox |
| `knowledge/domain.go:215-239` | RecallEvidence 含 KB、文档、Chunk、索引版本、rank、score | 作为 retrieval_id 的现有锚点；需要补 report 与引用使用关系 |
| `knowledge/migrations/002_recall_evidence.sql` | PostgreSQL 保存检索证据和原查询 | 保留现有审计合同；分析读 GreptimeDB，原查询不无条件复制到普通日志 |
| `ai-artifacts/zh-CN/skills/knowledge-recall/SKILL.md` | 只读实时查询及引用要求 | 新增受控报告步骤和结构化报告工具；正文指令不能保证实际执行 |
| `contracts/execution/manifest/v1alpha1/model.go:328` | RuntimeHook 有 name/version/failurePolicy | 缺统一阶段、条件、配置 schema、超时和执行回执；目前仅配置透传，Runner 未实现 dispatcher |
| `libraries/telemetry/otel.go:71-138` | 官方 SDK、OTEL_*、traces/metrics、可选 content logs | 质量 Logger 必须独立于 CaptureContent；Record 当前还要求 TaskID，不能直接套给无 Task 的 AgentBot Turn |
| `deploy/observability/collector-greptimedb.yaml` | 三种信号分别导出 | 现有 logs filter 只保留 content，会丢弃质量事件；新增独立过滤与质量 exporter |

CodeGraph：本轮 sync/complete，2162 文件；语义查询找到 Recorder、Runner Observability 和 Manifest。Hook 动态适配、SQL、Collector YAML 与 Skill Markdown 用定向源码读取补足。未验证线上版本、Collector 运行态或端到端投递。

补充源码核对：`codec.go:291-299` 仅校验 Hook 三个字段非空；`components/agent-runner/internal/execution/supervisor/manifest_materializer.go:37-87` 将 Agent 写入 profile 并物化 Skill/MCP，没有执行 Hook。`components/console/web/src/lib/http-api.ts` 的 Hooks 为 unknown[]，也没有阶段编辑合同。V1 必须新增 Runner dispatcher 与 typed API，不能把“配置存在”报告为阶段已执行。

## 数据流与责任

```mermaid
flowchart LR
  K[知识检索服务] --> I[受控事件入口与持久 outbox]
  H[Runner / Runtime Hooks] --> I
  S[Skill 完成报告工具] --> I
  I --> O[OTel SDK / OTLP]
  O --> C[OTel Collector]
  C --> G[GreptimeDB]
  G --> A[异步质量分析]
  A --> I
  G --> Q[授权查询 API]
  Q --> U[知识质量看板]
  A --> W[优化待办与人工审核]
  W --> P[知识文档发布]
  P --> R[评测集复测]
  R --> I
```

- 检索服务记录客观事实：耗时、授权结果、命中、实际版本、错误。
- Skill 上报主观使用反馈：哪些结果被使用、帮助在哪里、哪些不足；不能声明人工确认或覆盖执行器记录的失败。
- Runner/Runtime 记录生命周期、取消、超时与报告缺失；不伪造 Skill 正常完成。
- Collector 做校验后的分流与投递，不执行模型评估或充当任务调度器。
- 分析 Worker 生成评估和建议。文档修改走原有保存、版本发布和索引流程。
- GreptimeDB 保存遥测事实、评估结果和建议生成事件；PostgreSQL 保存策略版本、幂等接收记录、outbox/作业水位及待办审批状态。知识正文继续归知识数据面。OTLP 是遥测传输标准，不替代事务命令和授权。

## 标准 OTel 与业务字段

使用官方 OTel SDK，通过 OTLP 向 Collector 发送三类信号。标准化的是传输、Resource、Instrumentation Scope、时间戳、TraceId/SpanId 与信号模型；知识质量语义使用自有 `fusion.knowledge.*`、`fusion.hook.*` 命名空间，不声称它们是 OTel 标准字段。

| 信号 | 内容 | 约束 |
|---|---|---|
| Traces | recall、skill invocation、tool、hook、analysis 的耗时与因果关系 | 保留执行 span；异步分析新建 trace 并用 Span Link 关联，不重开已结束 span |
| Logs | retrieval.completed/failed、skill.reported、report.missing、evaluation.completed、suggestion.created | 结构化、可去重、独立于 Trace 采样及正文开关；用于分析事实 |
| Metrics | 召回率、检索准确率、回答准确率、引用支持率、评估覆盖，以及检索计数、失败、时延、缺报和积压 | 低基数标签；禁止 query、document_id、run_id、用户 ID 成为指标标签 |

Resource 放 service.name/version、环境等稳定属性；每次事件的身份放 Log/Span 字段。公共事件信封：

- `event_id`：持久化生成，重试不变；`schema_version`、`event_name`。
- `occurred_at`、OTel observed timestamp、`producer_id`、`producer_sequence`；不假设多进程共享全局序号。
- `organization_id`、`workspace_id`：来自可信执行身份；不能相信 Skill 自报租户。
- `run_id`、可空 `task_id/work_node_id/session_id/turn_id`、`attempt`、`runtime_generation`；无 Task 的对话也有 Run 与 Turn。
- OTel TraceId/SpanId；跨 HTTP/gRPC 传播可信 trace context，不能拿 trace ID 当授权依据。
- `skill_invocation_id`、Skill release/digest、`retrieval_id`（复用 evidenceId）、`report_id`、`evaluation_id` 按事件类型出现。
- `hook_id/version/phase`、`policy_revision/digest`、`producer_kind`、`evidence_refs`。
- `outcome`、规范化 `error_code`、`duration_ms`、`data_completeness`；耗时由单调时钟计算。

检索事件附 KB 范围、top_k、返回数量、命中列表及 rank/score/文档 revision/索引版本。score 是检索相关分值，不是准确率。大列表采用有序分片，保留 expected/recorded 数与 digest，截断必须显式标识，不能静默丢弃。

`retrieval_id` 标识一次实际查询，网络重投不生成新 ID；真正再次检索生成新 ID。重试执行产生新 attempt 和 invocation ID。复用旧结果时明确 `reused_from_retrieval_id`，不能算成新查询。

## Skill 完成上报

新增平台工具 `knowledge.reportUsage`，CLI 名称建议 `fusion-knowledge report --file <report.json>`；属于待实现合同。Skill 源码增加结束前调用要求，由平台工具把报告与当前可信 Run/Turn/invocation 绑定。

```json
{
  "schemaVersion": "1",
  "reportId": "report-example",
  "skillInvocationId": "invocation-example",
  "executionOutcome": "succeeded",
  "retrievals": [
    {
      "evidenceId": "recall-example",
      "uses": [
        {"documentId": "doc-example", "revisionId": "rev-example", "chunkId": "chunk-example", "usage": "cited"}
      ],
      "helpfulness": "partial",
      "issueCodes": ["missing_detail"],
      "suggestion": "补充配置生效条件与验证步骤"
    }
  ],
  "answerRef": "answer-example",
  "completionSummary": "已完成配置核对，生效条件仍需补证据"
}
```

`usage` 可取 used/cited/rejected；helpfulness 为 helpful/partial/unhelpful/unknown。每条 use 必须能在对应 evidence 的命中中找到；answerRef 在相同授权域解析。未知引用拒绝并给出可修复错误，重复 reportId 同内容返回既有回执，不同内容冲突。修订报告用新 reportId 加 supersedes，不覆盖历史。

区分三种状态：执行器的 execution_status、报告的 report_status、评估的 evaluation_status。上报 outcome 标记为 agent_self_report，实际成功由执行器确认。工具返回 accepted 只表示持久接收；exported、queryable、analyzed 分开，OTLP/HTTP 200 不代表分析完成。

Skill 没有原生调用生命周期时，只有显式工具调用才能建立 confirmed invocation。读取 SKILL.md、把 Skill 物化到目录、最终回答提到 Skill 都不算执行完成。此类 runtime 标注 unsupported/partial，并使用 Turn 终态报告；不得推断出“100% Skill 覆盖率”。

## Hooks 阶段与配置

统一的是 Fusion 语义阶段，不直接照搬某一 CLI Hook 名称。由 runtime adapter 声明 supported/emulated/unsupported 与证据来源；emulated 必须有平台真实边界，不能由模型文本推断。

| 平台阶段（提案） | 触发者 | 默认动作 |
|---|---|---|
| run.start / turn.start | 编排器、会话桥接 | 建关联上下文，绑定配置 revision |
| worknode.start / worknode.complete / worknode.error | DAG 执行器 | 关联 WorkNode 与 attempt，排队阶段报告 |
| model.before / model.after / model.error | 能观测请求的模型调用边界 | 关联模型调用与检索上下文引用；不支持时明确 unavailable |
| skill.start | 显式调用器或支持的 adapter | 记录 Skill 身份及 invocation |
| retrieval.before | 知识服务 | 实时授权、记录策略与输入引用 |
| retrieval.after / retrieval.error | 知识服务 | 记录 evidenceId、命中、耗时或失败原因 |
| tool.before / tool.after / tool.error | 受控工具执行器 | 记录工具事实；与 recall 事件按调用 ID 关联，不重复计数 |
| skill.complete / skill.error | 调用器和报告工具 | 接收使用报告、记录执行终态 |
| turn.complete / run.complete | 会话桥接、编排器 | 封存已知事件清单，安排事后分析 |
| turn.error / run.error / run.cancel | 编排器 | 补终态、检查缺报；崩溃由恢复巡检依据持久执行态补偿 |
| feedback.received | 用户反馈 API | 增量评估，保留反馈者权限与来源 |
| document.published | 文档发布与索引服务 | 等新 revision ready 后重跑相关评测集 |

阶段仅负责生成分析请求并持久排队，不在业务 Hook 中等待模型评估。同一 phase 按 order、hook ID 稳定排序，逐个持久入队；重入以 run/turn/attempt/phase/handler digest 幂等。每个 Hook 都有 started/completed/failed/skipped 回执；completed 指该 handler 的职责完成，排队 handler 的成功不等于分析成功。每条 Hook 有 ID、发布版本/digest、phase、order、enabled、when、timeout、failurePolicy、typed config、所需能力和配置 schema。条件采用允许列表表达式；V1 只支持平台发布的 handler，不提供任意 shell/外部 webhook 配置。

配置归属：平台维护 Collector 地址/认证、Handler 注册表、正文与保留上限；Workspace 管理启用范围、评估方式和预算；Agent/Flow/WorkNode 引用发布后的 profile；Skill 声明报告 schema/能力需求，不携带数据库凭据或改写上层策略。覆盖顺序为平台默认 → Workspace → 执行定义允许覆盖项，上层禁止项不可被下层重新启用。正文捕获需同时获平台和 Workspace 允许。

创建 Run、开始 Turn 时解析并冻结有效策略 revision/digest；长会话新 Turn 可采用新策略。记录每次实际文档版本，但不冻结 Knowledge 数据或授权；撤权/隐私收紧即时生效，并记录 policy.override 事件。离线复测固定评测集和候选文档版本，需要当前有效权限。

以下是产品配置示意，不是当前可运行 Manifest 或 Collector 配置：

```yaml
apiVersion: fusion/v1alpha1
kind: KnowledgeQualityProfile
metadata:
  name: workspace-default
  revision: 1
spec:
  collection:
    enabled: true
    content: references_only
    criticalEventSampling: 1.0
  reporting:
    mode: explicit_skill_report_with_turn_fallback
    missingReportAfter: 60s
  hooks:
    - id: record-recall
      handler: knowledge-retrieval@1.0.0
      phases: [retrieval.after, retrieval.error]
      timeout: 500ms
      failurePolicy: durable_async
    - id: accept-skill-report
      handler: knowledge-usage-report@1.0.0
      phases: [skill.complete, skill.error]
      timeout: 500ms
      failurePolicy: durable_async
    - id: schedule-analysis
      handler: knowledge-quality-analysis@1.0.0
      phases: [turn.complete, run.complete, run.error, run.cancel, feedback.received]
      timeout: 500ms
      failurePolicy: durable_async
  analysis:
    mode: asynchronous
    automatic: rules_only
    modelEvaluationProfileRef: null
    modelEvaluationRequiresBudget: true
    suggestionAction: create_review_item
```

默认 60 秒仅为迟到宽限建议，500ms 是本地持久入队等待建议，不是模型执行上限，均需容量测试调整。配置页展示每个阶段“继承来源、实际 handler、支持状态、最近回执、失败策略”；未知阶段或不支持的强制 Hook 在配置校验时拒绝，不能保存后静默跳过。新增阶段字段须扩展、版本化现有 RuntimeHook 合同，不另造脱离 Manifest 的运行配置。

观测 Hook 投递失败不翻转业务执行成功；持久队列不可用时明确 degraded/drop 计数，禁止伪造 durable 回执。鉴权等原有业务门禁继续 fail closed，不能套用观测 Hook 的失败策略。

## GreptimeDB 存储与可靠性

复用现有 `opentelemetry_traces` 和指标路径。新增逻辑数据集：

| 数据集 | 默认建议保留期 | 内容 |
|---|---|---|
| `fusion_knowledge_events_v1` | 30 天 | 检索、使用报告、Hook、投递和生命周期元数据 |
| `fusion_knowledge_evaluations_v1` | 90 天 | 评估版本、分值/判定、覆盖、证据引用及建议生成事件 |
| `fusion_knowledge_content_v1` | 7 天，默认关闭 | 受治理的查询、答案、建议正文和评估依据片段 |
| OTLP metrics | 30 天 | 召回率、准确率、覆盖率及其分子/分母，还有运维与性能聚合；文档明细从去重事件下钻 |

这是 V1 产品建议，未更改既有 trace 7 天/content 7 天策略。新增 content 表避免把 Task 必填的会话内容 schema 强套给无 Task 的知识查询。content_ref 过期后标 evidence_expired；90 天评估不承诺仍可查看 7 天前正文。纯规则评估可使用元数据；references_only 下模型评估仅可按现时授权读取保留的准确 revision，取不到就 insufficient_evidence，不能拿新版本替代历史依据。

Collector 增加独立 `logs/knowledge` 与 `logs/knowledge_content` 白名单分流和 exporter，正文继续隔离。官方 OTLP/HTTP 编码不变；表路由/typed pipeline 为 GreptimeDB 后端配置。预建 schema，未知版本进入受控隔离路径，禁止自动展开任意属性生成无限列。当前部署文件固定 v1.1.4，而核对官方页面为 1.2；pipeline、DDL、删除、指标映射需在实际固定版本实测，不直接照搬新版配置。

采用至少一次投递：可信入口本地 WAL/服务 outbox → SDK/Collector → GreptimeDB。启用 Collector file_storage 持久队列；现有配置只有 sending_queue，不能称为已持久。保留有界空间、重试退避和积压/丢弃告警；恢复按原 event_id 与 occurred_at 重放。

去重不依赖 OTel exactly-once：数据库候选唯一身份为 `(workspace_id, producer_id, event_id, occurred_at)`，TIMESTAMP 使用原始事件时间，不用每次重试接收时间。预建非 append、last_row 表以支持同键重放与受控清除；event_id 主键基数和查询成本须基准验证。查询及聚合以稳定事件身份去重，不能对 SDK 重放的 Counter 再求和作为业务准确分母。去重事件与评估结果是质量指标的可复核来源；分析器必须将召回率、准确率等聚合结果正式导出为 OTel Metrics，写入 GreptimeDB 指标表，支持趋势和告警。Logs 用于下钻证据，不能用“可从日志计算”替代质量 Metrics 交付。

事务型 PostgreSQL RecallEvidence 与新增 outbox 在同一事务提交，保留现有审计失败语义；不得为了让遥测“不阻塞”而吞掉现有审计持久化失败。跨 Sandbox 无共享事务的事件使用本地 WAL 和明确的接收回执。分析投递水位与终态均允许乱序；缺报状态可被后到报告修正，历史判定保留。

## 事后分析与质量口径

分析器消费去重事件，持久保存分页游标并重叠扫描 observed_at 时间窗，避免仅按 occurred_at 漏掉延迟事件。终态 + 宽限期触发首轮分析；扫描和源事件 manifest 对账，检测丢失，迟到报告/人工反馈触发新版评估。队列任务以 `(run/turn, evidence-set-digest, evaluator-version, policy-revision)` 幂等，不因重复终态执行两次；分析自身事件不再次触发自己。

先做确定性规则：无结果、索引未就绪、检索失败、报告缺失、使用了未命中文档、反馈指出过期/冲突。模型辅助评估由 Workspace 显式选择有版本的 evaluator/profile 和预算后启用；记录模型、协议、评估模板版本、成本、时间、输入证据 digest、评测集版本与样本选取规则。机器判定是建议，人工确认独立保留；不能互相覆盖。

| 指标 | 分子 / 分母或计算 | 展示约束 |
|---|---|---|
| 无结果率 | 成功检索且 hit_count=0 / 成功检索 | 排除权限拒绝、取消和网络失败，单独统计这些错误 |
| 检索失败率 | 技术失败检索 / 已结束的允许检索 | 无结果不是失败；取消独立展示 |
| 使用率 | 报告声明 used/cited 的检索 / 报告覆盖的成功检索 | 标记为 Agent 报告；同时显示报告覆盖率 |
| 引用验证率 | 可验证引用 / 可检查的引用 | 引用存在不等于答案正确 |
| 报告覆盖率 | 已有有效终态报告的 invocation / 应上报 invocation | 显示 runtime 支持范围与缺报、迟报 |
| 评估通过率 | pass / (pass + fail) | 按人工、规则、模型分开展示；unknown/skipped 单列，显示 n 和覆盖率 |
| Recall@K | top K 命中标注相关项数 / 标注相关项总数 | 仅用于有标注评测集；相关集为空的样本排除并说明 |
| 回答正确率 | 人工或指定 evaluator 判正确 / 有效评估答案数 | 标明评测来源、版本、覆盖与样本偏差，不外推全部请求 |

### 质量 Metrics 为 V1 必交付项

质量分析器按有版本的评测口径计算以下指标，并使用 OTel SDK 导出到 GreptimeDB。名称为 Fusion 自定义指标提案；比例取值为 0～1，UI 显示百分比。

| OTel Metric | 含义与口径 |
|---|---|
| `fusion.knowledge.retrieval.recall` | Recall@K：召回的标注相关项数 / 全部标注相关项数 |
| `fusion.knowledge.retrieval.precision` | 检索准确率 Precision@K：返回结果中被判相关的项数 / 被评估的返回项数；注明最多 K 条 |
| `fusion.knowledge.answer.accuracy` | 回答准确率：正确答案数 / 有效评估答案数 |
| `fusion.knowledge.citation.support_rate` | 引用支持率：有证据支持的引用陈述数 / 已评估的引用陈述数；与引用可解析率区分 |
| `fusion.knowledge.evaluation.coverage` | 评估覆盖率：有有效评估的合格样本数 / 应评估的合格样本数 |
| `fusion.knowledge.report.coverage` | 上报覆盖率：有效报告数 / 应上报 invocation 数 |

每个比例指标同时导出 `.numerator` 和 `.denominator`；另导出有效样本数 `fusion.knowledge.evaluation.samples`、未知样本数 `fusion.knowledge.evaluation.unknown` 和结果更新时间。前端与告警须同时读取样本数、覆盖率和新鲜度。分母为零不导出比例值，显示未评估，不能填成 0% 或沿用无标记的旧值。

V1 使用固定小时窗口聚合快照，以 Gauge 导出比例及对应窗口计数，窗口结束时间作为数据时间戳；不能对这些窗口计数使用 Counter 的 rate，也不能跨次抓取求和。迟到事件和复评修订重算同一窗口，投影版本入库并选择最新有效版本；避免重复累加。窗口去重和更正写入必须在固定 GreptimeDB 版本验收。跨窗口默认以分子总和 / 分母总和计算 micro 比例，不能平均百分比；后续若提供 macro 平均，必须另列并命名。

指标维度限定为受治理的 Workspace/知识库作用域、评估来源（人工/模型/规则）、评估器版本、评测集版本、K 与 aggregation；仅允许发布后的有限版本和必要组合，并设基数预算。不将每次 Run 的 policy digest、查询、文档、用户或动态时间窗 ID 放入标签。跨库整体与单库统计分别生成，整体按样本身份去重，不能把多个 KB 的同次检索分母直接相加。

召回率需要完整的标注相关项集合；只有命中列表时不能计算真实 Recall。检索准确率与回答准确率按来源分系列，Skill 自评只能进入单独的自评指标，不能作为已验证准确率。首版即交付这些指标的生产、存储、查询和缺数据语义；数据不足显示未评估，不把能力推迟为仅有日志的后续项。

未调用 Knowledge 不是召回失败；“应该检索却没检索”属于独立的任务策略评估。重跑评估保留新旧结果；每组只选对应策略下有效最新版本聚合，不能混合 evaluator 版本形成虚假趋势。

优化建议包括 target document/revision、issue type、证据引用、建议修改位置、预期改善、来源和待复测问题。按文档版本与问题聚类去重。审批状态用 open → accepted → editing → published → verified/rejected；发布不等于改善，只有针对固定评测集的复测才可标 verified。

## 看板与配置体验

知识库左栏增加「知识质量」，默认当前用户可见范围；单库详情有同名入口。顶部有时间、知识库、执行来源、Skill 和评估来源筛选，以及采集延迟、支持范围与覆盖率提示。主体四个页签：

1. 概览：查询量、无结果率、检索 P95、报告/评估覆盖、待处理问题；召回率、检索准确率、回答准确率作为正式指标入口，数据不足显示未评估。
2. 检索与使用：查询 → 召回证据 → Skill 使用报告 → 最终引用 → 执行 Trace。
3. 问题与优化：有证据的建议列表，处理人、文档版本、审核与复测入口。
4. 评估与复测：评测集、评估器版本、对比结果与 unknown 原因。

Workspace 的「知识质量设置」维护采集/报告/评估策略和 Hooks 阶段表；平台可观测性设置维护 Collector/GreptimeDB。每个阶段可展开实际有效配置和配置来源，提供模拟事件校验与投递回执。普通知识维护者无需编辑 OTLP endpoint。

所有看板、统计、明细和内容查询走服务端当前 RBAC。跨库统计按可见 KB 重算，不能泄漏不可见库的标题、查询或小样本聚合。撤权后重新读取历史证据仍须鉴权；报告与队列身份不能扩大授权。查询与正文按需获取并审计；query hash 使用租户域 keyed hash，不能把原文或普通可枚举 hash 放入指标。

删除使用既有 tombstone/purge 模式扩展到质量 content、评估正文与队列重放屏障；正文删除不应被重试重新写回。权限不可见、内容过期、尚未采集、采样排除和服务不可用在 UI 分开呈现。

## 实施切片与验收

1. 定义版本化事件、报告与 Hook profile 合同；以现有 RecallEvidence 做第一条垂直链。先补质量 Logger/Collector 分流及幂等接收，不写新看板假数据。
2. 增加报告工具与 Skill 完成步骤，接入支持的 Runner/Turn 终态和缺报补偿。公布各 runtime 实际覆盖矩阵。
3. 实现去重查询、规则分析、待办及知识质量 UI；默认模型评估关闭，审核后发布。
4. 增加有预算的模型评估、人工标注评测集及发布后复测，保留新旧版本证据。

必须验证：

- 一次真实授权 Recall → evidenceId → Skill report → 标准 OTLP → GreptimeDB SQL 回读 → 看板明细，三类信号均关联正确。
- 关闭 content 仍有质量 Logs；普通 content filter 不吞质量事件，正文不进入 trace/metric。
- 重试、重复 completion、乱序、Collector 重启、进程崩溃、队列满、GreptimeDB 离线恢复，业务计数不重复；独立显示欠采集和未知结果。
- Turn 取消/超时/缺报和迟报可恢复；不支持 Skill lifecycle 的 runtime 不冒充覆盖完整。
- 跨 Workspace 伪造 evidenceId、Skill invocation、reportId 和撤权访问均被拒绝；删除后重放不能恢复正文。
- 召回率、检索准确率、回答准确率等实际作为 OTLP Metrics 写入 GreptimeDB 并回读；规则/模型/人工系列、分子分母、覆盖率、版本与样本数可核对；分母为零、迟到复评、重复导出和跨窗口加权均有验收，缺失样本不当零分。
- 文档版本 A 使用报告 → 审核发布 B → 固定评测集复测，历史评估仍指向 A；没有完整历史证据时明确不可复现。
- 实际固定 GreptimeDB 版本完成 schema/pipeline、幂等、TTL/purge 与指标映射验证；模型分析延迟和成本不能加入业务 Hook 同步时延。
- 实现 UI 后再按前端 ADR 完成共享合同、类型、production build 和 390/768/1024/1440px 真实浏览器验收。本轮仅文档校验，不宣称上述功能验收已通过。

## 关联设计

- [现有 GreptimeDB 可观测性设计](/technical/observability-greptimedb-redesign.md)
- [Task 与 Agent 执行可观测性](/technical/adr/task-agent-observability.md)
- [Knowledge 保存与 Agent Memory 边界](/technical/adr/knowledge-save-and-chat-capture.md)
- [System Skill 源码与动态物化](/technical/adr/system-skill-source-and-sandbox-injection.md)

### 2026-09-13：冻结 Hook 时长的协议修正

已冻结 Runner 仅支持整数秒 ISO-8601 时长。平台本地持久入队等待采用 `PT1S`（将早期 500ms 建议量化为一秒），仍严格大于零且不超过五秒。下发 Manifest 时仅将 knowledge-quality@1.0.0 历史错误值 `PT500MS` 转换为该默认值；不修改持久化冻结记录，其他合法的精确 Hook 配置原样保留。共享解析器保持严格，不引入非标准 MS 语法，不更换原任务冻结的 Runner 镜像、模型或执行幂等标识。
