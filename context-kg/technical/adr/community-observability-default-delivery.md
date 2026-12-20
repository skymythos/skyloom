---
type: Architecture Decision
title: Community Edition 可观测性默认交付
description: 规定 Community Edition 可观测性组件、许可边界与默认交付拓扑。
tags:
- architecture
- observability
- community
- licensing
- kubernetes
- victoria
- s3
status: stable
links:
- architecture-overview
- task-agent-observability
- current-slice-quality-strategy
- todo
updated: 2026-08-17
evidence_count: 18
---

# Community Edition 可观测性默认交付

> 此 ADR 的 Victoria 交付记录是历史证据。当前默认安装由 [Kubernetes Helm 三环境部署](kubernetes-helm-environments.md) 管理 GreptimeDB 与 OTel；文中旧 `deploy/kubernetes` 清单不能作为现行操作路径。

## 决策

Fusion 默认可观测性交付只使用 Community Edition 和开源组件，不把任何 VictoriaMetrics Enterprise 能力、镜像、License Key 或商业支持合同设为安装和运行前置条件。三类信号分别由 VictoriaMetrics、VictoriaLogs、VictoriaTraces Community Edition 持久化，OpenTelemetry Collector Contrib 作为唯一应用写入入口；Fusion Console 仍是面向最终用户的产品界面，浏览器不得直连三个存储 Backend。

默认发行物必须锁定无 `enterprise` 后缀的镜像和 Chart 值，禁止设置 `license.key`、`license.secret`、`-license` 或 `-licenseFile`。VictoriaMetrics、VictoriaLogs 和 VictoriaTraces Community Edition 当前采用 Apache-2.0，可随 Fusion 商业部署和交付，但发行包必须保留第三方 License/Notice、生成 SBOM、标注本地修改且不得暗示 VictoriaMetrics 商标背书。Grafana OSS 采用 AGPLv3，只作为默认关闭、独立进程部署的运维附加项；Fusion 不修改、静态链接或嵌入其代码，客户启用时随包提供对应源码获取和许可证说明。正式商业条款仍需由交付方的法务复核。

## 默认组件边界

| 能力 | 默认组件 | 发行状态 | 边界 |
| --- | --- | --- | --- |
| Trace | VictoriaTraces Community cluster | 必选 | 保存 Span；控制面通过 VictoriaTraces Adapter 查询 |
| Metrics | VictoriaMetrics Community cluster | 必选 | 保存低基数平台与执行聚合指标；不把 Task/Run ID 做时序标签 |
| Logs | VictoriaLogs Community cluster | 后续（本轮暂缓） | 保存结构化应用与 Sandbox stdout；敏感正文继续遵守 Telemetry 隔离规则 |
| 收集与路由 | OpenTelemetry Collector Contrib | 必选 | 对应用只暴露 OTLP；负责批处理、限流、重试和三信号路由 |
| 产品展示 | Fusion Console + Control Plane Adapters | 必选 | Workspace 鉴权、Run 状态、关联查询和清除审计均由 Fusion 负责 |
| 运维展示 | VMUI、VLUI；Grafana OSS | 可选 | 仅管理员访问；Grafana 是独立网络服务，不成为 Console 运行依赖 |
| 对象归档 | S3 或 S3-compatible storage | 生产必选 | 离线归档和灾备，不是 Victoria 在线透明对象存储层 |

## 数据链路

```text
Agent Runtime / Control Plane
  ├─ OTLP traces + metrics ───────────────┐
  └─ structured JSON stdout ─ OTel Agent ─┤
                                           ▼
                              OTel Gateway Service :4317/:4318
                                ├─ metrics → vminsert
                                ├─ logs    → vlinsert
                                └─ traces  → vtinsert

Fusion Console → Control Plane
                  ├─ Metrics Adapter → vmselect
                  ├─ Logs Adapter    → vlselect
                  └─ Traces Adapter  → vtselect

Storage snapshots / closed partitions → Archive Jobs → S3
```

应用和 Sandbox 只能感知集群内 OTel Gateway Service，不能获得 `vminsert`、`vlinsert`、`vtinsert` 或 S3 凭据。生产使用三副本 Gateway Deployment、PodDisruptionBudget、反亲和和带 PVC 的 `file_storage` persistent queue；节点日志使用 OTel Collector DaemonSet 的 `filelog` receiver，再发送到 Gateway。应用日志默认走结构化 stdout，避免同时启用 SDK OTLP Logs 导致重复写入。

## Agent Runtime 注入合同

Control Plane 在创建 Observability Run 后，将以下不可变配置写入 `SandboxSpec`，Kubernetes Provider 再渲染为 Runner 容器环境变量并把 Collector authority 加入 NetworkIntent allowlist：

```text
OTEL_EXPORTER_OTLP_ENDPOINT=http://fusion-otel-gateway.observability.svc.cluster.local:4318
OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
OTEL_TRACES_EXPORTER=otlp
OTEL_METRICS_EXPORTER=otlp
OTEL_SERVICE_NAME=fusion-runner-controller
FUSION_OBSERVABILITY_RUN_ID=<immutable runId>
```

`service.namespace=fusion`、`service.version`、`deployment.environment`、`k8s.cluster.name` 等低基数值进入 OTel Resource。结构化 stdout 后续必须包含 `trace_id`、`span_id`、`run_id` 和受控错误分类，DaemonSet 负责补充 Kubernetes 元数据。当前代码已下发统一 OTLP endpoint、trace 和 metric exporter，但尚未下发 `runId`；固定 Agent counter 为支持产品页精确查询而保留 Workspace/Task/Stage/Attempt 标签，生产前必须通过序列预算、保留期和基数告警验证。

## 当前实施切片

2026-08-17 的本地交付只实现 Sandbox Agent Trace 与 Metrics，不实现 Logs，也不采集 Kubernetes 集群指标。单节点 VictoriaTraces、VictoriaMetrics、Collector、Control Plane Victoria Adapter、Attempt Trace 展示和 Task Metrics 展示已经落地；VictoriaLogs、生产 Community 集群、在线冷热迁移与 S3 归档仍是后续阶段，不能由本地单节点 smoke 推断为已交付。

当前 Agent Metrics 使用受控的 Workspace/Task/Stage/Attempt 标签支持产品页精确查询。该标签集合只允许出现在固定 Agent counter 上；Session ID、Trace/Span ID、Tool Call ID、模型正文和用户文本不得进入时序标签。生产上线前必须完成序列预算、保留期、容量压测和基数告警；若规模证明 Task 标签不可接受，则改为按 Trace 投影按需聚合，而不是引入 Kubernetes 基础设施指标。

## Community 生产拓扑

初始生产基线按一个 Region、一个 Kubernetes 集群设计：

| 层 | 无状态副本 | 有状态副本 | 默认数据盘 |
| --- | ---: | ---: | --- |
| OTel Gateway | 3 | 0 | 每 Pod 小型持久队列 PVC |
| VictoriaMetrics | 2 × `vminsert`，2 × `vmselect` | 3 × `vmstorage` | 热层 SSD、冷层 HDD/低成本块存储 |
| VictoriaLogs | 2 × `vlinsert`，2 × `vlselect` | 3 × `vlstorage` | 热层 SSD、冷层 HDD/低成本块存储 |
| VictoriaTraces | 2 × `vtinsert`，2 × `vtselect` | 3 × `vtstorage` | 热层 SSD、冷层 HDD/低成本块存储 |

VictoriaMetrics 默认优先使用云厂商已复制的持久卷并保持应用层 `replicationFactor=1`；若底层盘不提供所需耐久性，再使用三个以上 `vmstorage` 和 `replicationFactor=2`，同时配置查询去重。VictoriaLogs 和 VictoriaTraces 的 cluster sharding 不能替代灾备，默认依赖耐久 PVC、跨可用区调度和 S3 归档；若业务要求单节点或单可用区故障期间仍保证完整日志/Trace 查询，则建设两套独立存储组并在 Collector 层双写，不能把“有三个 storage Pod”误报为已有两份数据。

所有有状态组件必须配置固定版本、反亲和、PDB、资源 requests/limits、容量告警和只允许 Collector/Control Plane 访问的 NetworkPolicy。Community 版没有自动发现 `vmstorage` 的 Enterprise 能力，扩缩容通过受控配置变更、滚动发布和 canary 查询完成。

## 在线冷热与 S3 归档

推荐默认保留矩阵如下；具体天数允许通过安装 values 调整，但不能改变“在线盘可查询、S3 离线恢复后查询”的合同：

| 信号 | 热层 | 在线冷层 | S3 归档 |
| --- | --- | --- | --- |
| Trace | SSD 0–7 天 | HDD 8–90 天原始分区 | 90 天后按日分区归档，按需恢复并 attach |
| Logs | SSD 0–14 天 | HDD 15–90 天原始分区 | 90 天后按日 snapshot 归档，按需恢复并 attach |
| Metrics | SSD 0–30 天原始样本 | HDD 31 天–13 个月的 recording-rule 聚合 | 每个 `vmstorage` 周期性快照和增量备份 |
| Run 索引 | PostgreSQL 0–90 天明细索引 | 91 天–13 个月归档目录和聚合 | 清除墓碑与归档目录按合规期保留 |

VictoriaMetrics Community 不使用 Enterprise downsampling、multiple retentions 或 `vmbackupmanager`：`vmalert` recording rules 在写入时生成固定粒度聚合，原始与冷聚合进入不同集群或租户；每个 `vmstorage` 由 CronJob/sidecar 调用 Community `vmbackup` 写入独立 S3 prefix，并定期执行 `vmrestore` 演练。VictoriaLogs 使用按日 partition snapshot 加 `rclone` 上传 S3；VictoriaTraces 先 detach 已关闭日分区，完成第二次一致性同步后上传 S3。日志和 Trace 从热盘迁往 HDD 后由相应 select 层同时查询两组存储。

S3 prefix 固定包含 `environment/signal/cluster/storage-node/date/format-version`，对象开启服务端加密、生命周期转低频/归档存储、跨账号读取隔离和 checksum manifest。归档 Job 成功条件同时包括对象上传、校验和核对、Catalog 提交和可恢复性抽样；仅有对象存在不能标记 `available`。

## 归档目录、恢复与清除

PostgreSQL 新增逻辑目录 `observability_archives`，至少保存 `run_id`、`signal`、`time_range`、`object_prefix`、`checksum`、`format_version`、`source_cluster`、`status`、`archived_at`、`restored_at`。Run 状态扩展为 `archived`、`restoring`、`restored`，恢复创建隔离的临时查询组，设置 TTL，并由 Workspace Admin 审批和审计；Console 不得把 S3 对象直接返回浏览器。

在线清除与 S3 备份不是同一操作。清除 Run 时先写不可逆 purge tombstone，再删除三个在线 Backend 中可精确定位的数据；所有后续 restore job 必须先回放 tombstone，禁止已删除数据重新可见。若客户启用 S3 Object Lock/WORM，产品必须明确显示“在线已清除、归档待合规到期”，不能承诺立即物理删除被锁对象。

## Enterprise 能力的 Community 替代

| 不使用的 Enterprise 能力 | Community 默认方案 |
| --- | --- |
| Downsampling | `vmalert` recording rules 预计算固定粒度聚合 |
| Multiple retentions / retention filters | 按信号、保留期拆分集群或租户，由 Collector/vmalert 显式路由 |
| `vmbackupmanager` 自动备份 | Kubernetes CronJob + `vmbackup`/`vmrestore` + 自建 Catalog 和告警 |
| Storage 自动发现 | GitOps 更新 storage 列表、滚动无状态层并执行 canary |
| 组件 mTLS 与自动证书 | Service Mesh 或 cert-manager + Gateway/NetworkPolicy |
| Advanced auth/rate limiting | Control Plane 鉴权、Community `vmauth`、Ingress/Gateway 限流和租户隔离 |
| Enterprise 支持/LTS | 固定社区版本、内部升级窗口、回归环境、SBOM/CVE 扫描和自有支持 SLA |

## 实施阶段

### P0：信号与身份合同

1. 将 `runId` 冻结进 `SandboxSpec`，贯穿 Trace、Log 和 Control Plane 查询；补齐 propagation 与删除 Task 后查询测试。
2. 从 Metrics 属性中移除 Workspace/Task/Run/Stage/Attempt 高基数标识，建立低基数指标目录和 cardinality budget。
3. 统一 JSON stdout schema 和敏感字段 allowlist；明确只采 stdout Logs，不启用重复的 SDK Logs exporter。

### P1：三 Backend Community 接入

1. 新增 VictoriaTraces、VictoriaMetrics、VictoriaLogs Control Plane Adapters 和 conformance tests；API、查询语言和表结构不得穿透 RPC。
2. 新增 Collector Victoria preset，将三个 exporter 配置、队列、重试、memory limiter 和 health check 固化；本地单节点 preset 用于开发，生产 preset 指向 cluster insert services。
3. Console Run 详情增加 Trace 瀑布、执行聚合指标、关联日志页签和 Backend 部分降级证据。

### P2：生产集群与运维展示

1. 增加独立 `observability` Namespace 的 Community Helm/Operator values、NetworkPolicy、PDB、PVC、资源和告警规则；生产清单补齐 OTel env 注入。
2. 提供 VMUI/VLUI 管理入口；Grafana OSS 保持默认关闭的独立 add-on，并提供三类数据源和管理员 Dashboard。
3. 压测峰值 ingest、查询并发、单 Pod/单节点故障和 Collector 队列恢复，依据实测调整副本与磁盘而非把基线当容量结论。

### P3：冷热、S3 与合规删除

1. 部署按日分区迁移、`vmbackup`、`rclone`、Catalog、校验、告警和最小权限 S3 凭据。
2. 实现按 Run 恢复、临时查询组、TTL 清理和 purge tombstone 回放。
3. 每季度执行 Metrics、Logs、Traces 各一次随机时间窗恢复演练，记录 RPO、RTO、checksum 和查询一致性。

### P4：发行与商业交付门禁

1. 构建时拒绝 `enterprise` 镜像/tag、License Key 配置和 Enterprise-only CR 字段。
2. 随安装包生成组件版本清单、Apache-2.0/AGPLv3 notices、SBOM、镜像 digest 和修改说明。
3. 升级前运行 Adapter conformance、OTLP canary、归档恢复及删除不复活测试；未通过时不发布。

## 验收标准

1. 新 Agent Task 的 Trace、Metrics、Logs 均可按同一 `runId` 在 Console 查询；Task 和 Runtime 删除后，保留期内仍可查询。
2. 任一 Backend 故障只让对应信号显示 `degraded`，不得阻塞 Task，也不得把空结果标记为 `available`。
3. Metric cardinality 压测中不存在 Task/Run/Stage/Attempt 维度时序，新增 label 必须通过预算门禁。
4. OTel Gateway Pod 重启后持久队列继续发送；单个 insert/select Pod 故障不影响服务入口。
5. 热层过期数据能在在线冷层查询；S3 数据只有恢复并校验后可查询，Console 明确显示恢复状态。
6. 三种信号各完成一次 S3 恢复演练；已 purge 的 Run 在恢复任何旧归档后仍不可见。
7. 发行物扫描不含 Enterprise 镜像、二进制、Key 或配置，并包含完整第三方 notices 和 SBOM。

## 非目标

- 不把 S3 描述为 Victoria 的在线对象存储或透明查询层。
- 不在默认交付中复刻 Enterprise 的动态多保留期、自动降采样或备份管理控制面。
- 不允许 Console 浏览器直连 Victoria、Grafana 或 S3，也不把完整 Prompt、回复、命令输出、Diff 和 Secret 纳入默认 Telemetry。
- 不承诺 Community Edition 自带厂商 SLA；Fusion 商业支持覆盖自身集成、配置和运维流程。

## 证据

- 本地实现：`components/control-plane/internal/bot/task/orchestration/manager.go`、`libraries/telemetry/otel.go`、`libraries/telemetry/http_backend.go`、`components/control-plane/internal/observability/run/service.go`、`components/console/web/src/pages/observability-runs-page.tsx`、`deploy/observability/kubernetes-collector.yaml`、`deploy/kubernetes/local.yaml`、`deploy/kubernetes/tencentcloud.yaml`。
- Victoria 官方：`https://docs.victoriametrics.com/enterprise/`、`https://docs.victoriametrics.com/victoriametrics/cluster-victoriametrics/`、`https://docs.victoriametrics.com/victoriametrics/vmbackup/`、`https://docs.victoriametrics.com/victorialogs/`、`https://docs.victoriametrics.com/victorialogs/cluster/`、`https://docs.victoriametrics.com/victoriatraces/`、`https://docs.victoriametrics.com/victoriatraces/cluster/`。
- OpenTelemetry 官方：`https://opentelemetry.io/docs/collector/deploy/gateway/`、`https://opentelemetry.io/docs/collector/install/kubernetes/`。
- Grafana 官方：`https://grafana.com/licensing/`。

## 相关页面

- [Fusion 系统架构与技术决策地图](/technical/architecture-overview.md)
- [Task 与 Agent 执行可观测性](/technical/adr/task-agent-observability.md)
- [当前纵向切片质量策略与验证边界](/quality/current-slice-quality-strategy.md)
- [企业级 Agent 工程闭环产品推演](/tasks/todo.md)
