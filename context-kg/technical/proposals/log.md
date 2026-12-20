# 技术提案变更记录

## 2026-12-12

- 新增 [Fusion 执行架构与故障恢复设计](execution-reliability-and-scale.md) 及架构图，记录派发回执、受管运行、工作区版本、查询与容量验收方案。仅为设计草案，未实施，不替代现行架构决策。

## 2026-11-09

- 新增 [Astryx 与 TDesign 前端生成辅助方案调研](astryx-tdesign-integration.md) 草案：用 `@astryxdesign/cli@0.7.11` 在仓库外完成无 Core 薄 integration 联调，记录可用命令、Core 依赖与 `init`/`doctor --built` 的规则冲突，比较四条路线并建议优先做 Fusion 本地页面上下文查询与内容合同。仅调研，未改业务代码或引入依赖。

## 2026-11-05

- [Assistant 诊断 Code Mode 与可执行经验学习方案](assistant-diagnostic-code-mode.md) 开始开发：接通 TS/Node 执行、原生诊断 MCP、固定目标 Task 查询桥、本地源码与终态采集及执行 Trace。控制面 ACK/outbox、完整分页、经验学习扩展和固定 Skill 尚未完成；未部署或发布，不替代现行 ADR。

## 2026-11-01

- 整理[原生 Harness 统一纳管与业务解耦](../native-harness-unification.md)草案，核对四种 runtime 的当前消费入口、contracts 依赖约束、原生 owner 与文件隔离；覆盖三类业务、成员协作和单一安装输入。仅设计，未改前端或运行代码，不替代现行 ADR。

## 2026-10-26

- 按用户追加授权实现通知与Pull，补齐PG/SQLite权威源、首连接协商、共享模式门槛、旧运行时兼容和正文退避；长期选择记录为[ADR](../adr/console-state-notifications.md)，验收矩阵迁入[独立用例](../../quality/test-cases/console-state-notifications.md)。本地实现、测试、合入与正式部署分别验收。
- 新增 [SkyBot 状态变化通知与按需 Pull](skybot-state-notification-pull.md) 草案，区分当前轮询事实、目标通知版本协议、前端 Pull 协调、跨副本及开发机恢复边界与分阶段验收。仅设计，未改运行代码或部署；不替换现行 HTTP/SSE ADR。
