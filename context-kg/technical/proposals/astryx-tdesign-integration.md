---
type: Technical Proposal
title: Astryx 与 TDesign 前端生成辅助方案调研
description: 实测 Astryx CLI 在无 Core 条件下对 TDesign 项目的可用性，比较全量接入、薄 integration、本地工具与现有规范四条路线并给出建议。
tags: [astryx, console, frontend, tdesign, cli, mcp, proposal]
status: draft
updated: 2026-11-09
sources:
  - resource: ../research/astryx-frontend-engineering-layout.md
    title: Astryx 前端工程与布局经验及 CLI/MCP 源码调查
  - resource: ../standards/console-frontend.md
    title: Fusion 当前前端工程与验收规范
  - resource: ../adr/console-tdesign-base-ui.md
    title: TDesign、assistant-ui 与共享交互权威基线
  - resource: ../../../components/console/web/src/components/product/page.tsx
    title: Fusion 页面框架与内容轨道
  - resource: ../../../components/console/web/package.json
    title: Console 当前依赖与脚本
  - resource: https://github.com/meta/astryx/tree/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c
    title: Astryx 固定源码版本
---

# 1. 结论摘要

**建议不把 Astryx 作为 Fusion 前端的设计系统或生成主流程，也不接入 Astryx Core、`astryx init` 生成的代理指引或 `astryx doctor --built` 门禁。** 推荐继续以现有 Skill、`context-kg` 规范和共享 UI 为权威，按需在仓库内实现小的页面上下文查询与组合检查；Astryx 的模板优先、结构化诊断和证据评审可作为设计参考。

如果仍希望验证“外部 CLI 发现现有 Fusion 组件”的收益，只做一次性、可回滚的薄 integration PoC。PoC 的结论不能直接转为生产依赖；至少要通过真实失败用例证明它能减少重复分标题和不当表述，才考虑扩大。

本结论基于源码调查和仓库外最小联调，未修改业务代码，也未完成浏览器验收。

# 2. 调研方法与证据

## 2.1 版本与夹具

- Astryx 源码：本地 `main`，HEAD `b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c`；仓库内 CLI 版本 `0.7.12`，LICENSE 为 MIT（Copyright (c) 2026 Meta Platforms, Inc.）。
- 实际联调使用 npm 发布的稳定版 `@astryxdesign/cli@0.7.11`；`0.7.12` 只有 canary 系列可安装，未使用 canary。
- 夹具位于仓库外临时目录：一个私有 integration 包 `@fusion/console-ui`，包含一个 `PageHeader` 组件文档与实现、一个 `fusion-settings` 页面模板、一篇 `fusion-layout` 参考文档，以及声明 `integrations: ['@fusion/console-ui']` 的 `astryx.config.mjs`。
- 夹具未安装 `@astryxdesign/core`，未安装 TypeScript；这正好覆盖“只保留 TDesign、不引入 Astryx 运行时”的目标条件。
- 未在仓库内安装任何 Astryx 依赖，未运行 `init` 改动仓库文件，未启动 Console。

## 2.2 无 Core 条件下的实测矩阵

| 能力 | 命令 | 实测结果 | 判断 |
| --- | --- | --- | --- |
| 文档检索 | `astryx docs`、`astryx docs fusion-layout --json` | 退出 0；integration 文档按 `copy: "project"` 返回 | 可用 |
| 全局搜索 | `astryx search "Page Header"` | 退出 0，但只返回 CLI 自带文档；未返回夹具中的 `PageHeader` 组件 | 不发现本地 integration |
| 模板列表 | `astryx template --list` | 可列出 `fusion-settings`；同时列出大量 Core 模板 | 可发现 integration 模板 |
| 模板复制 | `astryx template fusion-settings <out>` | 退出 0，复制生成 `<out>/page.tsx` | 可用 |
| integration 结构校验 | `astryx doctor integration validate <pkg> --json` | `validated: true`、`issues: []`；提示模板缺默认导出、组件缺示例，TypeScript 未安装导致文档类型检查跳过 | 可用，但有噪声 |
| integration CI 检查 | `astryx integration check --json` | 结构校验仍为 `validated: true`、`issues: []`，进程退出码为 1，输出含 `next: true` 的可执行提示 | 可接入，但要处理退出码语义 |
| 模板冲突检查 | `astryx doctor integration templates <pkg>` | `validated: true`、`conflicts: []` | 可用 |
| 文档质量检查 | `astryx doctor integration docs <pkg>` | 返回 `fluff`、`copiedPassages`、`strayPointers` 等结果，本夹具为空 | 可用，但只检查 integration 文档 |
| 组件冲突检查 | `astryx doctor integration components <pkg>` | `core_not_found` 错误；props 漂移检查因无 TypeScript 跳过 | 依赖 Core，不可用 |
| 组件查询 | `astryx component --list` | `ERR_CORE_NOT_FOUND` | 不可用 |
| 构建建议 | `astryx build "<idea>"` | `ERR_CORE_NOT_FOUND` | 不可用 |
| 环境诊断 | `astryx doctor` | `core-installed` 失败，退出 1 | 不适合作为 Fusion 门禁 |
| 产物检查 | `astryx doctor --built <dir>` | `built-astryx-usage` 失败（未使用 Astryx）；`built-astryx-purity` 把原生 `<header>`、`<h1>`、`<p>`、`<main>` 判为应替换为 Astryx 组件 | 与 Fusion 技术栈冲突 |
| 代理指引生成 | `astryx init` | 写入 `AGENTS.md`/`GEMINI.md`，要求导入 Core reset/CSS，写有 “No `<div>`” 和 “No StyleX/Tailwind compiler here — don't use xstyle/utility classes directly” | 与 Tailwind + TDesign 直接冲突 |

# 3. 能力边界

## 3.1 薄 integration 真正能提供什么

- **登记与发现。** `components`、`templates`、`docs` 可以指向私有包内的目录；组件文档的 `import` 指向 integration 自己的导出。CLI 能在 `template --list` 中发现并复制 Fusion 模板，也能读取 Fusion 自己写的参考文档。
- **文档一致性检查。** 安装 TypeScript 后，`doctor integration components` 可对照组件文档与类型检查 props 漂移；`doctor integration docs` 能检查文档空话、复制段落和失联指针。这些检查面向 integration 作者，不是页面生成结果。
- **可控的模板复制。** 模板源码在 Fusion 仓库内维护，复制结果不受 Astryx 默认模板结构影响。

## 3.2 它不能提供什么

- **不是 TDesign 运行时适配器。** 登记组件不会把 Astryx 的组件 API、DOM、主题 token 或模板翻译为 TDesign。Core 组件与 Fusion 共享控件仍是两套实现。
- **不能替代 `build` 与组件查询。** 无 Core 时 `component`、`build` 均失败；`build` 的 `FRAME`/`FOUNDATION` 仍固定假设 `AppShell`、`Layout`、`VStack`、`Heading` 等 Astryx 组件。
- **搜索不覆盖本地 integration。** `search` 只返回 CLI 自带文档；本地组件不会出现在结果里，发现能力弱于 `template --list`。
- **MCP 不读取本地 integration。** Astryx docsite 的 MCP handler 只注册生成的组件、文档、区块与模板 registry，`search`/`get` 不会读取仓库内私有包；并且它没有页面生成、代码检查或文案审查工具。
- **不能判断分标题和文案质量。** 模板评分 rubric 的七类权重是组件纯度、图标、CSS、布局、元数据、图片和代码质量，没有文案类别；`doctor --built` 只报告裸元素、图标和自定义样式。用户反馈的“分标题过多、表述不合适”仍需 Fusion 自己定义合同和评审。

## 3.3 与 Fusion 现行栈的硬冲突

| Astryx 默认假设 | Fusion 现行事实 | 后果 |
| --- | --- | --- |
| 导入 `@astryxdesign/core/reset.css` 与 `astryx.css` | Tailwind CSS v4 + TDesign 视觉层，`tdesignStyleBoundary` 主动剥离未分层 CSS | 两套 reset/全局样式叠加，主题和层叠顺序不可控 |
| 禁止 `<div>`，要求使用 Astryx 布局组件 | 页面与共享组件大量使用语义原生元素、Tailwind 工具类和共享 `components/ui` | 代理会按 Astryx 规则改坏现有结构 |
| 禁止直接使用 Tailwind/StyleX 工具类 | Fusion 的页面框架、密度和响应式全部依赖 Tailwind token 与容器查询 | 生成的代码与仓库规范相反 |
| `doctor --built` 以“是否使用 Astryx”为通过条件 | Fusion 的通过条件是页面合同、共享 UI 边界与 TDesign 基线 | 门禁会把正确实现判为失败 |
| `init` 直接改写 `AGENTS.md` | 仓库的代理入口与 Skill 由 `context-kg` 和 `.agents/` 维护 | 直接运行 `init` 会覆盖或污染项目入口 |

因此，**不能把 `astryx init` 生成的 AGENTS.md、`astryx doctor` 或 `doctor --built` 引入仓库**。薄 integration 也只能作为仓库外的实验，或在仓库内以显式、隔离的开发者工具存在。

# 4. 方案比较

| 维度 | A. 全量采用 Astryx | B. 薄 integration（保留 TDesign） | C. Fusion 本地工具 | D. 现状：Skill + 知识库 |
| --- | --- | --- | --- | --- |
| 运行时影响 | 新增 Astryx Core、主题、CSS、组件；与 TDesign 并存或替换 | 无运行时依赖，仅开发期 CLI | 无外部运行时依赖 | 无 |
| 是否保留 TDesign | 替换则违背现行 ADR；并存则两套设计系统 | 是 | 是 | 是 |
| 页面生成收益 | 模板与组件完整，但需全站迁移 | 只能复用 Fusion 模板与文档；`build`/组件查询不可用 | 可按 Fusion 语义提供页面上下文、模板和检查 | 已有约束，但缺乏可执行的页面上下文与检查 |
| 分标题/文案问题 | 无专门机制 | 无专门机制 | 可基于真实组合检查可见标题与说明 | 依赖模型自觉，复发风险高 |
| 维护成本 | 极高：迁移、主题、双栈、测试 | 中：文档元数据、模板副本、CLI 版本跟进 | 中高：自建查询与检查，但完全可控 | 低 |
| 主要风险 | 破坏现有视觉、交互和可访问性合同 | 无 Core 能力不稳定；升级可能改变边界；指引冲突 | 自建工具体量失控，重复已有规范 | 生成质量继续不稳定 |
| 结论 | 不建议 | 可做限时 PoC，不作为主线 | 建议作为主线 | 继续保留为权威与兜底 |

## 4.1 A. 全量采用

只有把 Astryx Core 作为新的设计系统才成立。这与 [TDesign 前端基线](../adr/console-tdesign-base-ui.md) 冲突，也意味着重新处理主题、密度、焦点、浮层、专业组件和全站页面。即使只做并存，两套 reset、token 和组件语义也会增加层叠与交互维护成本。当前没有证据表明其收益能覆盖迁移成本。

## 4.2 B. 薄 integration

这是唯一可能“保留 TDesign 又使用 Astryx CLI”的路线，但收益集中在模板发现与复制、文档阅读和 integration 文档一致性检查。它不能替代 `build`，不能通过 MCP 被发现，也不能检查页面文案。若目标是提升生成质量，投入产出比低于 C；若目标只是验证外部工具能否发现 Fusion 组件，值得做一次限时 PoC。

## 4.3 C. Fusion 本地工具

这与研究记录中的优先级一致：先做页面上下文查询，再做已知组合的内容合同，再做有证据的语义评审，最后按需包装 MCP。工具读取现有 `context-kg`、页面配方和共享组件目录，不维护第二份规则正文；检查基于真实父子组件渲染，而不是数源码 `h2` 或匹配关键词。它可以直接回答用户当前的问题，而不依赖 Astryx 的版本与 Core 假设。

## 4.4 D. 现状

现有 Skill 和规范已经覆盖页面类型、共享 UI、布局职责与验收，但它们的执行仍依赖代理阅读和自觉。用户观察到的复发问题说明“只有提示”不足；D 应作为权威保留，同时补上 C 的可执行部分，而不是继续堆叠同义提示。

# 5. 推荐路线

1. **保留现状权威。** 继续使用 `fusion-console-ui`、`fusion-local-verify`、`console-frontend.md` 和页面合同测试；不引入 Astryx Core，不运行 `astryx init`。
2. **先做只读页面上下文查询。** 输入页面类型、独立/内嵌用途和目标文件，返回现有参考页面、共享组件用法、适用规范链接和本次需验证的合同。复用 `context-kg` 作为唯一规则来源。
3. **为已知组合建立内容合同。** 检查页面标题、分区标题、字段标签和保存入口的归属；单字段分区不机械追加同名标题，内嵌表单由父级决定是否显示对象标题。静态检查只覆盖可确定的结构，跨组件与动态标题用真实渲染语义树验证。
4. **语义评审输出可核对证据。** 对每条建议给出可见文本、位置、上层已表达的信息、用户是否需要该决策，以及建议原文/改文；自动化意见默认是待核对发现，不直接作为门禁。
5. **用真实失败用例评估。** 从近期重复标题、重复说明、内嵌双保存的修复中选 2～3 个用例，固定模型、初始代码和验收口径，比较有/无工具辅助的冗余信息、误删必要语义、任务完成和调用成本；有改善证据后再扩大强制范围。

优先级：**页面上下文查询 → 已知组合的内容合同 → 有证据的语义评审 → 按需增加 MCP 接入**。CLI/MCP 只改变知识到达模型的方式，真正阻止复发依赖可执行检查、组件默认值和真实生成用例上的验证。

# 6. 若做 B：PoC 范围与验收

## 6.1 范围

- 在仓库外或隔离的开发者目录建立私有 integration，登记 2～3 个现有共享组件（如 `PageFrame`、`PageHeader`、`PageSection`）和 2 个页面模板（如设置页、目录页）。
- 固定 `@astryxdesign/cli` 版本；不安装 Core；不运行 `init`；不把生成的 `AGENTS.md` 放入仓库。
- 只验证“发现、复制、文档阅读、integration 自身校验”，不验证 `build`、`component`、MCP 或 `doctor --built`。

## 6.2 验收标准

1. `template --list` 能列出登记的 Fusion 模板，复制结果能通过 Fusion 的 typecheck/lint，并使用 `PageFrame`/`PageHeader` 而不是 Astryx 组件。
2. `docs` 能读取 Fusion 自己的页面与布局文档，输出不夹带 Core CSS 安装指令。
3. `doctor integration validate` 与 `integration check` 的结构校验通过；安装 TypeScript 后，props 漂移检查能发现一次人为制造的文档/类型不一致。
4. 不把 `doctor --built`、`astryx init` 产物或 Core 依赖加入仓库；删除 integration 包和 `astryx.config.mjs` 即可完全回滚。
5. 用 2～3 个真实失败用例比较有/无该 integration 的生成结果；若重复分标题、重复说明或人工改写次数没有下降，判定 PoC 失败。

## 6.3 中止条件

- CLI 升级后无 Core 的模板/文档能力失效，或要求安装 Core 才能继续。
- 维护 `.doc.mjs` 元数据与真实组件 API 的漂移成本高于收益。
- 复制出的模板仍需要大量手工改造，或代理继续按 Astryx 默认规则生成代码。
- 无法在不污染 `AGENTS.md` 的前提下让代理稳定使用该 integration。

# 7. 风险与维护边界

- **版本耦合。** 联调使用稳定版 `0.7.11`，本地源码为 `0.7.12`；CLI 处于快速迭代期。任何接入都必须固定版本，并把升级视为独立变更。
- **Core 假设可能加强。** `component` 已强制 `requireCoreDir`，`build` 和默认指引也假设 Core；当前“无 Core 可用”的模板与文档能力不是稳定合同，升级可能收紧。
- **代理指引冲突。** `init` 生成的规则明确禁止 Tailwind 工具类并要求 Core CSS；一旦进入仓库，会与 `CLAUDE.md`、Skill 和前端规范直接冲突。
- **元数据漂移。** integration 的组件文档、模板文档和实际实现是两份事实源；没有自动生成或持续校验时，会逐渐失真。
- **许可证。** Astryx 为 MIT，复制源码或模板时仍需保留版权与许可声明；本方案不建议复制其模板或样式代码。
- **MCP 边界。** 远端 docsite MCP 不会发现本地 integration；若要 MCP，需要本地服务并复用 Fusion 自己的目录与 API，而不是依赖 Astryx 官网 handler。

# 8. 待决策点

1. 是否批准先实施 C 的第一阶段“只读页面上下文查询”，范围为现有页面配方与共享组件目录，不新增运行时依赖？
2. 是否需要进行 B 的限时 PoC？若需要，建议限定 1～2 天、仓库外夹具、上述验收标准，失败即停止。
3. 是否允许把 `@astryxdesign/cli` 作为开发期依赖引入？当前建议不引入；若做 PoC，只在隔离目录安装并固定版本。

# 9. 相关页面

- [Astryx 前端工程与布局经验](../research/astryx-frontend-engineering-layout.md)
- [前端工程与验收](../standards/console-frontend.md)
- [Fusion Console TDesign 与 assistant-ui 统一前端技术方案](tdesign-console-migration.md)
- [Console TDesign 与 assistant-ui 前端基线](../adr/console-tdesign-base-ui.md)
