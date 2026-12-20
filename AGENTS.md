# Fusion 项目代理入口

对话、计划、文档与交付说明使用中文；代码、命令及协议字段保留原文。

## 不可自动化边界

1. **范围与授权**：保留无关 dirty/untracked；暂存与提交仅含本任务内容。未经明确授权不提交、推送、合并或部署；部署与升级不做备份（除非当次明确要求）。
2. **代码为真**：当前实现以代码、测试与可执行检查为准，不得将历史文档或缺陷当已批准规则；未跑的检查必须明示“未验证”，禁止绕过门禁。
3. **检查与高危分流**：常规改动跑受影响包单测与 `git hook run pre-push -- --force`（首次或缺失 hook 运行 `make install-git-hooks`）；高危改动（认证/安全、计费、DB 迁移、共享契约、生产部署配置）须走分支/PR 并运行 `make verify-heavy`。

## 实证保留的领域入口

仅加载命中的领域入口；模块内部跨层同步清单见 [Console Web 边界](components/console/web/AGENTS.md) 与 [Control Plane 边界](components/control-plane/AGENTS.md)：

| 任务范围 | 入口 |
| --- | --- |
| Console 前端页面、共享组件或布局 | [fusion-console-ui](.agents/skills/fusion-console-ui/SKILL.md) · [Console 规范](context-kg/technical/standards/console-frontend.md) |
| 内置 RuntimeTool / MCP 装配 | [工具装配规范](context-kg/technical/standards/runtime-tools.md) |

专项可执行工具：`scripts/local-verify/`（本地验证栈与桌面视口截图）、`make formal-smoke`（`scripts/formal/` TLA+/Lean 4）、`python3 scripts/context-kg/scripts/context_kg_lint.py context-kg`（知识库校验）。
