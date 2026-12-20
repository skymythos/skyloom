# SkyMythos / Fusion Observability Architecture

可观测体系分为**开源社区版（CE）轻量双层模式**与**商业企业版（EE）内置深度诊断与合规审计模式**：

## 1. 开源社区版（CE）：PostgreSQL 轻量运行看板 + 标准 OTel / Grafana 外接

开源版无需额外部署 GreptimeDB 状态存储：
- **内置轻量运行与用量看板**：控制面直接在现有 PostgreSQL（`observability_runs` 表）维护近 90 天运行索引，Console 开箱展示总运行次数、成功率、Input/Output/Cache Token 用量、预估花费、P50/P90 耗时、模型消耗排行与带 `TraceID` 的执行记录明细表。
- **标准 OpenTelemetry 上报与 Grafana 看板**：Runner 与控制面原生支持标准 `OTEL_*` 环境变量（默认不采集会话正文 `FUSION_OBSERVABILITY_CAPTURE_CONTENT=false`）：
  ```text
  OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
  OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
  OTEL_TRACES_EXPORTER=otlp
  OTEL_METRICS_EXPORTER=otlp
  ```
- 参考无状态 Collector 配置：`deploy/observability/collector-otel-ce.yaml`
- 开箱即用 Grafana 看板模板：`deploy/observability/grafana/skymythos-overview.json`（直接导入 Grafana 并绑定 Prometheus 数据源即可查看 Turn 吞吐、Token 分类消耗速率、Prompt Cache 命中率与各阶段 P50/P95 延迟；单次执行的 `TraceID` 可在 Tempo / Jaeger 中检索完整分布式 Span）。

---

## 2. 商业企业版（EE）：GreptimeDB 深度 AI 语义诊断与 Prompt 合规审计

商业企业版的默认深度遥测存储后端是 GreptimeDB。Runner 只发送标准 OTLP 到 Collector；Runner 和浏览器都不直连存储，提供单次执行内置 Trace 瀑布流、System Prompt / Skill / Tool 上下文窗口占比拆解，以及带 RBAC 查看留痕与一键合规擦除（Purge）的 Prompt/Response 正文审计。

默认链路：

```text
Runner OTLP traces/metrics/logs
  -> OpenTelemetry Collector
  -> GreptimeDB
       opentelemetry_traces              7d，执行元数据
       OTLP metric tables               30d，聚合指标
       fusion_observation_content_v1     7d，Prompt/Response 会话正文
```

这里的 Prompt / Response 指 ACP 会话里可见的用户与助手消息，不等同于模型供应商收到的完整请求：当前数据不包含系统提示、完整历史、工具协议封装等内容。正文使用独立的 typed table，不塞进 Span attributes，也不会被 Run 列表或 Trace 查询预取。

## 历史独立部署参考

本目录保留旧的独立清单、SQL 和排障资产，不能作为当前安装 SOP。新的 Helm 安装由 [部署说明](../helm/README.md) 与 Chart 统一管理 GreptimeDB、初始化与 OTel Collector；不要对同一 namespace 再 apply 下列旧清单。

以下命令仅用于理解或维护既有的旧资源，执行前必须确认资源所有权：

```sh
FUSION_HELM_VALUES=/secure/helm-private.yaml deploy/helm/deploy-local.sh
```

也可以单独准备后端：

```sh
kubectl apply -f deploy/observability/local-greptimedb.yaml
kubectl -n fusion rollout status statefulset/fusion-greptimedb --timeout=240s
bash deploy/observability/configure-greptimedb.sh

kubectl -n fusion create configmap fusion-observability-environment \
  --from-literal=GREPTIMEDB_ENDPOINT=http://fusion-greptimedb:4000 \
  --from-literal=GREPTIMEDB_DATABASE=public \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl -n fusion create configmap fusion-otel-collector-config \
  --from-file=config.yaml=deploy/observability/collector-greptimedb.yaml \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl apply -f deploy/observability/kubernetes-collector.yaml
```

Runner 使用标准环境变量：

```text
OTEL_EXPORTER_OTLP_ENDPOINT=http://fusion-otel-collector:4318
OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
OTEL_TRACES_EXPORTER=otlp
OTEL_METRICS_EXPORTER=otlp
OTEL_LOGS_EXPORTER=otlp
FUSION_OBSERVABILITY_CAPTURE_CONTENT=true
```

控制面查询配置：

```text
FUSION_OBSERVABILITY_BACKEND=greptimedb
FUSION_OBSERVABILITY_QUERY_ENDPOINT=http://fusion-greptimedb:4000
FUSION_OBSERVABILITY_DATABASE=public
FUSION_OBSERVABILITY_CONTENT_TABLE=fusion_observation_content_v1
```

## 数据治理

- 正文采集必须显式开启；生产环境默认应保持关闭，直到完成数据分级、告知与审计策略。
- Console 只有 Run 所有者和 Workspace Admin 可以显式点击后读取正文；页面不会后台预取。
- 正文表是非 append-only 表，支持按 Workspace + Task 立即删除；Trace 表保持 GreptimeDB 的 append-only 模式并依赖 7 天 TTL。
- 正文最多采集每条 1 MiB，超出时保留截断标识与原始大小；表不为原文建立全文索引。
- 本地清单使用集群内无认证服务。生产环境必须启用认证/TLS，并将凭据放入 Secret。

## 其他 preset

- `collector-clickhouse.yaml`：保留为宽表 OLAP、大规模跨 Run 分析的备选，不是默认路径。
- `collector-victoria.yaml` 与 `local-victoria-single.yaml`：仅用于旧部署迁移和回滚；本地一键部署不再创建 VictoriaMetrics / VictoriaTraces。


## 升级：内容表 model_call_id

已有环境在升级后先执行 `greptimedb-content-model-call-migration.sql`，再重建 content pipeline，使新写入的 Prompt/Response 记录带上 `ModelCallID`；新建环境直接使用 `greptimedb-content.sql` 与 `greptimedb-content-pipeline.yaml`。
