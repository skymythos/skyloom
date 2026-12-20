# Skyloom Observability (OpenTelemetry & Grafana)

开源社区版（Community Edition）采用轻量的**PostgreSQL 运行看板 + 标准 OpenTelemetry / Grafana 外接**架构，无需额外维护专用时序数据库：

- **内置轻量运行与用量看板**：控制面直接在现有 PostgreSQL（`observability_runs` 表）维护近 90 天运行索引，Console 开箱展示总运行次数、成功率、Input/Output/Cache Token 用量、预估花费、P50/P90 耗时、模型消耗排行与带 `TraceID` 的执行记录明细表。
- **标准 OpenTelemetry 上报与 Grafana 看板**：Runner 与控制面原生支持标准 `OTEL_*` 环境变量（默认不采集会话正文 `FUSION_OBSERVABILITY_CAPTURE_CONTENT=false`）：

```text
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
OTEL_TRACES_EXPORTER=otlp
OTEL_METRICS_EXPORTER=otlp
```

## 目录资产

- `collector-otel-ce.yaml`：无状态 OpenTelemetry Collector 参考配置。
- `grafana/skymythos-overview.json`：开箱即用 Grafana 看板模板（绑定 Prometheus 数据源即可查看 Turn 吞吐、Token 分类消耗速率、Prompt Cache 命中率与各阶段 P50/P95 延迟；单次执行的 `TraceID` 可在 Tempo / Jaeger 中检索完整分布式 Span）。
