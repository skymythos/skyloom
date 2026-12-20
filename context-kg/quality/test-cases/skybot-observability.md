---
type: Test Case
title: SkyBot 可观测采集
description: 定义当前 PDE 会话链路的 Run 索引、调用追踪、用量、恢复与权限回归，区分源码验证与现场部署。
tags: [skybot, observability, pi, sqlite, postgres, telemetry, recovery]
status: stable
updated: 2026-10-26
sources:
  - resource: ../../technical/adr/task-agent-observability.md
    title: 可观测方案第 20 节
  - resource: ../../../components/agent-runner/internal/agentconversation/observability_test.go
    title: SQLite 摘要、用量与恢复回归
  - resource: ../../../components/agent-runner/internal/agentconversation/observability_telemetry_test.go
    title: 真实 SQLite 与内存 span exporter
  - resource: ../../../components/control-plane/internal/bootstrap/application/conversation_observability_test.go
    title: 后台收敛与权限回归
  - resource: ../../../components/control-plane/internal/observability/run/source_snapshot_test.go
    title: 来源版本与旧整行写保护
  - resource: ../../../components/sandbox/agent-sandbox/development_telemetry_test.go
    title: 新建与受控升级 OTLP 出口回归
---

# SkyBot 可观测采集

适用于个人开发机当前 AgentConversation 执行链路。测试使用真实 SQLite、隔离 PostgreSQL 与 OTel 内存 exporter；原生 executor 或远端 RPC 可替身。不得设置生产数据库 DSN；`pgtest.Isolated` 为每个 PG 场景建独立数据库。SKIP 不能记作 PG 验证通过，无浏览器或真实模型不影响验证后台数据合同。

| ID | 输入与时序 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| SKYOBS-01 | 多条 model_call + 零 completed；显式 turn 总量；未知用量；缓存与独立 reasoning | 终态与 Run 汇总不丢失、不双计；未知不能已知0，部分费用保留金额与缺价状态 | observability_test、既有 project_analytics_calls_test |
| SKYOBS-02 | 读版本 N 后提交 N+1，再 ACK N；ACK 丢失；SQLite 重开；旧库引用初始化 | 新版本仍待同步；重复不累加；epoch 保持；补建引用不重置已确认状态 | observability_test |
| SKYOBS-03 | queued/running cancel、Recover、FailInterrupted、成员终态；超过批次的失败记录 | 状态与 revision 同事务；公平轮转，失败项不永久挡住队首 | observability_test |
| SKYOBS-04 | 后台拉取，无 UI GET；PG 首次失败；ACK 丢失；停止/删除环境；源 RPC 临时故障 | PG 成功才 ACK，重放一个 Run；停止/删除无源 RPC，也不创建环境或续租，但已入库明细继续后台刷新 | conversation_observability_test |
| SKYOBS-05 | 错 owner/epoch、跨 Workspace、错误会话绑定、旧版本并发 | 拒绝归属变化，终态不回退，版本较新摘要保留 | source_snapshot_test、conversation_observability_test |
| SKYOBS-06 | PG 并发来源写入及旧整行 Upsert 与 purge 交错 | 一个 Run、来源版本和用量不回退，清除墓碑不复活 | 隔离 PG 来源投影测试 |
| SKYOBS-07 | 真实 Store + fake executor，两次 usage、重复原生帧、工具、失败/取消 | 标准父子树与 workspace/turn/run/call ID 一致；调用唯一，残留工具闭合；无正文或密钥属性 | observability_telemetry_test |
| SKYOBS-09 | 终态后立即删除会话，或确认终态后软删；成员只有 turn 总量；成员事件 >128 条含 JSON bool | 软删不丢最后版本，普通读取拒绝软删，Trace 收尾仍闭合；按页补投不丢帧，turn fallback 一次，回放失败保持 partial | observability_test、observability_telemetry_test、observability_telemetry_failure_test |
| SKYOBS-08 | 新建个人环境，或已停止旧环境镜像升级/重试/部分 target | 仅个人 runner 获标准出口，镜像/配置同一次 CAS；readback/fence 完整，旧 secret 引用保留；任意 env/凭据 URL 拒绝 | development_telemetry_test |

每项以实际成功执行记录为准；新增用例与映射本身不构成通过证据。最终命令、退出码、改动行覆盖率与 Review 保存在本地任务记录，交付同时说明未执行检查。

未验证边界：现场新镜像部署后的认证业务 E2E、真实模型与 Collector/Greptime 往返、生产负载和端到端延迟；SDK 并非持久 Trace 队列，SIGKILL 可丢明细。本次只合入源码，不据此声称现有部署已恢复。
