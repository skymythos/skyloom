# Kubernetes Agent Sandbox

本目录是独立 Go module，由 Control Plane 的 bootstrap 组合根直接装配 `Adapter`。它把 `libraries/sandbox-lifecycle` 的冻结 `SandboxSpec` 翻译为 Kubernetes Agent Sandbox CR；Controller 管理底层 Pod，内部 `kubeworkload` 拥有 PodTemplate、Secret 和 NetworkPolicy 翻译。

本实现支持 Task 与个人持久开发环境；不再包含旧直接 Pod Provider、旧 Handle 恢复、排空或故障回退。外部 Provider 与本模块没有源码依赖。

在本目录验证：

```sh
GOWORK=off go test -race ./...
GOWORK=off go vet ./...
GOWORK=off go build ./...
```

该模块随 Control Plane 构建，无独立 Provider 容器。三种实现的模块和协议边界见 [Sandbox](../README.md)。
