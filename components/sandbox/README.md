# Sandbox

所有内置 Sandbox 实现统一归属本目录；本目录本身不包含 `go.mod`，每种实现拥有独立 Go module。没有根 `providers/` 或嵌套 `sandbox/providers/`，不保留旧模块路径转发。历史外部插件 `cubesandbox`、`opensandbox` 与控制面 `external` Task Sandbox Provider 均已退役，外部云沙箱统一由控制面标准 E2B 协议（`libraries/e2bclient` + `internal/sandbox/e2bpool`）接入。

| 实现 | 模块与说明 | 接入边界 |
| --- | --- | --- |
| Agent Sandbox | [agent-sandbox](agent-sandbox/README.md) | 内置 Kubernetes Adapter，由 Control Plane 组合根装配 |

`agent-sandbox/internal/kubeworkload` 只属于 Agent Sandbox，负责把 `SandboxSpec` 翻译为 PodTemplate、Secret 和 NetworkPolicy。旧直接 Pod Adapter、恢复与排空包装器已删除。Agent Sandbox 只接受当前 Provider 身份，不处理 `kubernetes:` Handle。

唯一协议标识常量由 `contracts/provider/v1` 定义；Control Plane 不导入外部厂商 SDK。

## 验证与构建

仓库根 `go.work` 用于联合开发。每个 module 必须独立运行 `GOWORK=off go test ./...`、`go test -race ./...`、`go vet ./...` 和 `go build ./...`。根 `make check/test/build` 已纳入本目录模块；`make check-boundaries` 检查依赖方向和已退役目录（含 `cubesandbox`、`opensandbox`）回归。

Agent Sandbox 随 Control Plane 编译发布；部署说明见 [合仓与退役记录](MIGRATION.md)。

## 协议与发布

唯一正式协议和配置值为 `fusion.provider/v1`，没有旧协议选项或降级。
