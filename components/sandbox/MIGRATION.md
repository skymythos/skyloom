# Contrib 合仓记录

## 来源与历史

- 原仓库：`SkyMythos-ai/fusion-contrib`。
- 来源：最新 `main` 提交 `89f17e8e91a5e8564a5f29949740f5db05e47d2f`，包含 OpenSandbox 合并。
- 目标基线：fusion-harness `5f8535d0bbfa8f74e9dd6b1211df81e445ec1d27`。
- 导入在本地 `codex/provider-monorepo` 分支完成；合并提交以目标基线和原仓 main 为两个父提交，保留完整 contrib 历史，不 squash。原始内容可用 `git show 89f17e8e91a5e8564a5f29949740f5db05e47d2f:<原路径>` 核对。
- 原仓及其远端没有被删除、归档、推送或停用 CI；本记录不代表远端切换已完成。主工作区的既有架构修复与并行改动不属于历史导入提交。

## 2026-09-30 Sandbox 目录收敛

三个实现统一位于 `components/sandbox/{agent-sandbox,cubesandbox,opensandbox}`，各自拥有独立 Go module。根 `providers/`、Sandbox 内 `providers/` 以及父级 `sandbox/go.mod` 已删除，不保留旧模块导入路径；原合仓 Git 历史保持不变。

## 文件去向

源仓共有 61 个跟踪文件，其中 48 个 Provider 文件在首次合仓时保留在相同相对路径；下表给出本次目录收敛后的去向。迁入后 38 个 Provider 文件逐字节不变；变化集中在 module/锁文件、自引用入口、Dockerfile 与 README，未改 Provider 生命周期实现或协议。

| 源路径 | 当前去向 |
| --- | --- |
| `providers/cubesandbox/**` | `components/sandbox/cubesandbox/**`；独立 Module 和镜像 |
| `providers/opensandbox/**` | `components/sandbox/opensandbox/**`；保留 SQL migration、加密状态、Vault、execd 等实现 |
| `README.md` | `components/sandbox/README.md`，改为同仓维护入口 |
| `.gitignore` | `components/sandbox/.gitignore`，保持插件状态/凭据与构建产物排除 |
| `.github/CODEOWNERS` | 根 `.github/CODEOWNERS`，只继承 Provider 相关所有权 |
| `.github/workflows/cubesandbox.yml`、`opensandbox.yml` | 根 `.github/workflows/providers.yml` 双 Provider matrix；去掉跨仓 deploy key |
| `context-kg/technical/sandbox-provider-contract.md` | 曾迁为 `components/sandbox/contract.md`；2026-11-20 随外部插件契约退役移除 |
| 其余 `context-kg/**` | 原任务流水、目录索引和已废弃的兼容性评估保留在导入 Git 历史；当前长期规则归现有主仓 ADR，避免产生第二套知识库权威 |

## 验证范围

两个 Provider 保留 `GOWORK=off` 独立依赖闭包；本地 test、race、vet、build、mod verify 通过。根门禁包含核心禁止引用具体 Provider/厂商 SDK、Provider 禁止引用其他 Provider/Component 实现，以及实际 CLI 非零退出/修复通过夹具。真实 Cube/OpenSandbox 资源、Template、网络与模型 E2E 不在本次合仓验证范围。

两个 Dockerfile 均已从仓库根、无 SSH 转发构建成功；构建后的镜像在 `--network none` 下运行 `-h` 并验证 Provider 参数入口。默认工作区模式下的两个 Provider 测试也通过，Control Plane 实际依赖闭包不含具体 Provider 或厂商 SDK。知识库结构校验通过，保留既有未索引文档警告。

最终同步结果记录于主仓 `context-kg/tasks/todo.md`；本地构建不等同远端 CI 执行或生产部署。

## 2026-11-18 外部插件退役
随着 Fusion Managed Agents 采用标准 E2B 协议（`libraries/e2bclient` + `components/control-plane/internal/sandbox/e2bpool`）统一对接多集群云沙箱，`components/sandbox/cubesandbox`、`components/sandbox/opensandbox`、`deploy/prerequisites/opensandbox`、`components/control-plane/internal/sandbox/control/provider/v1` 与 CLI `--task-sandbox-provider=external` 分支已全部退役并由边界门禁禁止重新引入。原进程外 gRPC 契约（`contracts/proto/fusion/provider/v1/provider.proto`、`contracts/gen/go/fusion/provider/v1`、`contracts/provider/v1/conformance`）及已废弃的 `components/sandbox/contract.md` 已同步清理，仅保留 `contracts/provider/v1/protocol.go` 的协议版本常量。
