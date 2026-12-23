# Control Plane 跨层同步边界

- **契约真源**：修改 HTTP 接口先改 `api/openapi/{paths,schemas}/*.yaml` 再运行 `make openapi-generate`；跨进程共享模型归 `contracts/`。
- **巨包解耦**：`internal/bootstrap/application/`（装配）与 `internal/bot/chat/` 不再叠加新业务逻辑，新增子域独立建包。
- **跨层同步清单**：
  - 模型能力/配置字段：`internal/model/gateway/` → `internal/model/selection.go` → `internal/transport/httpapi/platformconfig/` → `internal/bot/chat/`（`domain.go`、`migrations/`、`postgres_repository.go`、切片 `==` 比较）→ `internal/bot/task/`（冻结恢复）→ `internal/execution/managed/` → `internal/agents/managedworker/` → `internal/bootstrap/application/` → 下游 `contracts/`、`libraries/harness/`、`components/agent-runner/`。
  - 持久化列：同步 SQL migration、repository 读写、冻结快照恢复与兼容测试。
  - IM / 调度 / 凭据入口：沿“配置权威 → 凭据 → 连接实例 → 入站路由 → 执行准入 → 回执出站”全链核对，避免单点修复。
