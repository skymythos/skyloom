# Skyloom Tests

本目录统一收口全仓的跨组件端到端测试、容器契约测试、Helm 渲染测试以及形式化验证规约（各 Go 模块与前端应用的单元测试仍就近保留在 `components/**` 与 `libraries/**` 内部）。

```text
tests/
├── e2e/
│   ├── agents/       # Agents/Flow 端到端部署脚本（deploy-agents-e2e.sh）、预设与场景测试
│   ├── bookworm/     # 本地多阶段 DAG（requirements -> frontend/backend -> review）端到端夹具
│   ├── knowledge/    # 本地 Embedding 与 Knowledge 端到端脚本及验收矩阵
│   └── smoke/        # 真实环境 smoke 与 context usage 验证
├── container/        # 容器镜像生命周期与运行时契约测试
├── helm/             # Helm Chart 渲染、环境预设、数据库同步与部署脚本离线测试
└── formal/           # 9 套 TLA+ 与 Lean 4 形式化验证规约及 SHA-256 同步清单
```

## 常用入口

- 离线 Helm 与部署脚本测试：见根目录 `Makefile` 的 `test` 目标。
- 形式化规约同步校验：`python3 scripts/quality/check_formal_sync.py check`。
- Agents 真实环境 E2E：`make deploy-agents-e2e`、`make e2e-agents-smoke`、`make e2e-agents`。
