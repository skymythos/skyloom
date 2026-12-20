---
type: Quality Verification
title: Lark 群协作与附件材料验收证据
description: 记录合入 main 前的代码范围、本地验证及用户负责的真实群验收边界。
tags: [lark, work, materials, verification]
updated: 2026-10-14
---

# Lark 群协作与附件材料验收证据

可信渠道收录全员发言及附件。只有任务发起人绑定 Fusion 并校验权限；普通成员无需绑定即可发言、上传及按 Lark 原生权限阅读。

任务先展示同一 Work、群工作卡及统一任务列表，再由受监督后台处理器解析 PDF、Word、Excel 和图片。需求、材料和报告分别版本化；材料缺口只由发起人重试或接受部分分析。正文引用核验固定材料的位置和供应商原消息链接；来源撤回禁止复用缓存，平台缓存默认保留 30 天并执行可恢复实际删除。

## 验证范围

原工作区已完成本地解析器、隔离 PostgreSQL、官方 SDK/MCP 协议 fixture、任务材料弹窗和报告来源只读检查。production CSS 浏览器检查覆盖 1024/1440/1920 桌面视口、键盘关闭与焦点恢复。图片首期采用 OCR，原图导入个人 Runner；这些证据不证明真实图形理解。

本次集成基于 main，保留其原有聊天、账号和导航接口。API 重新生成 467 个 operation ID；应用完整 race 回归退出 0（403.321s），groupchat、groupmaterials、nativereport、collaborationrun、governance、knowledge、discovery、HTTP taskruntime、runtimebridge、Lark SDK、imgateway 及 groupcontext 测试退出 0。

`go mod tidy` 无额外变化；组件边界检查退出 0；使用仓库原门禁检查新代码，三个受影响 Go 模块 lint 均为 0 issues。固定生产补丁覆盖 88 个 Go 文件，3082/3794 改动行已覆盖（81.23%），diff-cover 退出 0；没有排除未覆盖的生产路径。

前端类型检查、45 项相关/共享合同测试与 production build 退出 0；另补充 HTTP 环境下材料操作回执重用回归。材料操作复用仓库统一 UUID 兼容入口，不要求浏览器提供原生 randomUUID。以集成分支实际 production CSS 重新完成 1024/1440/1920 桌面检查；材料决策关联同一 Work/输入版本，历史报告来源只读，Escape 关闭恢复焦点。截图是本地 fixture，不是真实群验收。

## 真实群验收

用户后续在真实 Lark 群确认：未绑定成员上传并参与讨论，发起人建立任务，群工作卡持续更新，未绑定成员可打开共享云文档和原消息来源。另验证个人模型执行、修订材料的新版本及关键材料缺口处理。

真实群、真实个人模型和云文档阅读未在本地验证中执行。Slack 后置。未进行部署或发布外部测试消息。

## 检查入口与桌面证据

- `go -C components/control-plane test -race`：上述受影响包；使用隔离 PostgreSQL。
- `go test -race ./libraries/plugins/im/lark/... ./libraries/imgateway/... ./contracts/groupcontext/...`。
- `scripts/quality/go-check.sh lint HEAD`、`scripts/quality/new-file-length.sh --staged`、`scripts/check-component-boundaries.sh`。
- `pnpm --dir components/console/web check`、相关 `vitest run`、`pnpm --dir components/console/web build`。
- `make openapi-generate`：从当前合同生成后端与前端；覆盖率按固定生产 Go 补丁计算。

历史集成分支的 1024 / 1440 / 1920 本地 fixture 桌面截图已随原合入验收归档。
