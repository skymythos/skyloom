---
type: Research
title: Astryx 前端工程与布局经验
description: 对照 Astryx 与 Fusion 的布局和工程源码，结合无 Core 的最小 integration 联调核实 CLI/MCP 边界，提出组件职责、内容合同及分标题和文案复发问题的改进路径。
tags: [astryx, console, frontend, layout, components, testing, cli, mcp, 标题, 文案]
status: draft
updated: 2026-11-09
sources:
  - resource: https://github.com/meta/astryx/tree/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c
    title: Astryx 本地检出的固定源码版本
  - resource: ../standards/console-frontend.md
    title: Fusion 当前前端工程与验收规范
  - resource: ../../../components/console/web/src/components/product/page.tsx
    title: Fusion 页面框架与内容轨道
  - resource: ../../../components/console/web/src/components/product-shell.tsx
    title: Fusion 产品外壳与助手分栏
  - resource: ../../../components/console/web/src/components/product/page-contract.test.ts
    title: Fusion 页面结构和令牌合同
---

# Astryx 前端工程与布局经验

## 范围与证据

本次用户目标是参考本地 `astryx` 仓库检出副本，吸收适合 Fusion 前端的代码实现与布局经验。研究以源码为依据；文档中的目标与实际实现分别判断，不以其他项目当前的缺口代替本项目规范。

- Astryx：`main`，HEAD 为 `b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c`；调查时工作区干净，origin 指向 `meta/astryx`。下文外部源码链接固定到该提交。
- Fusion：调查基线为 `5aa2a71727f90b7293801275c7a6d4b613d66fbc`。下文 Fusion 源码路径均相对 `components/console/web/src/`。
- 联调：在仓库外临时夹具使用 npm 稳定版 `@astryxdesign/cli@0.7.11`，登记一个私有 integration；未安装 Core 与 TypeScript，未在仓库内安装依赖或修改业务代码。
- 本次交付只调整知识文档与现有规范，不修改业务源码；未启动两边应用、运行业务测试或完成浏览器验收。源码具备某项实现不等于已证明生产运行、可访问性或桌面布局正确。

## Fusion 已有的基础

| 能力 | 已核实的实现 | 吸收经验时的边界 |
| --- | --- | --- |
| 页面类型与内容轨道 | `components/product/page.tsx:14–48` 的 `PageFrame`、`MarketplacePageFrame`、`PageColumn` 分离边距、高度与最大宽度 | 沿用现有 variant；市场居中与工作台全高分别处理，不另建竞争页面外壳 |
| 区域随容器重排 | 同文件的 `PageSection` 建立 `@container`，`PageField` 和 `PageFormGrid` 使用容器 variant | 已有容器查询能力；重点是让助手固定后的实际可用宽度驱动布局 |
| Shell 分栏与偏好 | `product-shell.tsx:294–307` 的 Grid 及 `shell-sidebar-resizer.tsx:5–17` 的宽度常量与偏好 | 保留 240px 侧栏下限；优先整理空间归属和真实边界，而非照搬外部尺寸 |
| 页面与共享入口合同 | `components/product/page-contract.test.ts:72–110` 检查共享框架、市场轨道与部分目录的语义令牌；共享库导入边界另见现行规范 | 已有自动约束；后续补已知违例和真实组合覆盖，不把更多正则检查等同于布局证明 |
| 保存反馈入口 | `lib/settings-mutation.ts:6–10` 封装配置 mutation 的默认成功和失败反馈 | 复用现有入口，领域 hook 不再创建另一套通知和保存事实 |

## 六项值得借鉴的实践

### 1. 高度模式、滚动区域与键盘可达性一起设计

Astryx 的 `Layout` 区分 `fill` 与 `auto`；`LayoutContent` 默认承担 `height:100%`、`flex:1`、`minHeight:0`，只在显式 `isScrollable` 时启用自动滚动。`AppShell` 按高度模式决定滚动归属，并根据实际溢出决定主区是否进入 Tab 顺序。独立的 `useScrollRegionProps` 仅在溢出时提供滚动区域的名称与角色。

依据：[Layout 高度模式](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Layout/Layout.tsx#L98)、[LayoutContent](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Layout/LayoutContent.tsx#L37)、[AppShell 滚动和焦点](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/AppShell/AppShell.tsx#L1216)、[滚动区域属性](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/hooks/useScrollRegionProps.ts#L56)。

**在 Fusion 中吸收：** 现有 `catalog/workbench` 已表达部分页面差异，先补齐高度链与滚动宿主的职责，不增加同义的公共 API。对需要键盘独立滚动的区域，结合真实溢出核对聚焦和名称，避免所有布局容器无条件进入 Tab 顺序。只加 `overflow-auto` 无法弥补祖先缺失有限高度或 `min-h-0`。

### 2. 面板尺寸只有一个控制器，折叠包含焦点合同

Astryx 的 `LayoutPanel` 接入 `resizable` 后直接消费控制器尺寸，忽略另一份 `width`；clamp、snap、展开尺寸与折叠态持久化集中在纯尺寸模型。折叠时先把内部焦点移到 resize handle，下一次 commit 才给内容添加 `inert` 和 `aria-hidden`。表格收件箱模板还显式将分隔线归给 handle，避免面板与 handle 重复绘制。

依据：[尺寸唯一来源](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Layout/LayoutPanel.tsx#L254)、[折叠焦点处理](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Layout/LayoutPanel.tsx#L302)、[尺寸模型](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Resizable/resizableModel.ts#L22)、[模板分隔线组合](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/assets/templates/pages/table-inbox/page.tsx#L2647)。

**在 Fusion 中吸收：** 沿用共享 resizer 管理尺寸与本机偏好，面板只消费结果；折叠或移除面板时明确焦点去向，分隔线只保留一个绘制者。宽度不进入业务 URL 或服务端事实。Astryx 的 IDE 模板也有直接卸载面板、绕开上述集成的用法，因此不能仅因“官方模板”就推断焦点和内容状态均被保留。

### 3. 让子组件理解实际 inset，但先证明几何协议一致

Astryx 的 `LayoutContent` 将实际 padding 与 `--container-padding-*` 成对写入；嵌套 `Layout` 先抵消宿主 inset，再在内部重置变量，使表格、分隔线等全出血内容无需重复猜测父级 padding。这里解决的是容器几何信息的传递，主题 spacing token 只解决刻度取值，二者职责不同。

依据：[LayoutContent inset 发布](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Layout/LayoutContent.tsx#L44)、[Layout 抵消与重置](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/Layout/Layout.tsx#L69)。

**仅作为候选：** Astryx 自身的[容器 padding 记录](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/docs/architecture/container-padding.md#L368)承认 `LayoutPanel` 自动 padding 与发布值存在缺口；详情模板的 `Section` 还会主动抵消父 padding 后施加自身值。Fusion 当前优先让页头、工具栏和正文共用一个 `PageColumn`。确有跨容器全出血需求时，再在共享层评估 inset 协议，并用 production computed style 证明“变量等于实际 padding”；不能逐页添加负 margin 补偿。

### 4. 查询取消必须覆盖响应解析后的提交点

Astryx docsite 搜索在新输入到来时取消旧请求，使用 120ms debounce，并在响应解析后再次 `throwIfAborted()`，随后才更新展示结果；同时实现了单飞队列与独立冷启动预热。这是应用层实现，不能推断为整个组件库的数据层合同。

依据：[搜索取消与提交](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/apps/docsite/src/lib/cliSearchSource.ts#L143)、[队列等待](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/apps/docsite/src/lib/cliSearchSource.ts#L109)、[预热](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/apps/docsite/src/lib/searchWarmup.ts#L74)。

**在 Fusion 中吸收：** 使用现有 Query 与领域作用域处理取消、查询 key 和迟到回调；审查取消信号是否穿过网络边界，以及解析后的状态提交是否仍属于当前作用域。仅在已证明存在昂贵、互斥资源时评估单飞。Astryx 的队列使用模块级 `serverBusy/running`，直接复制到多面板、多工作区会引入相互阻塞；120ms 与 10s 等参数也不是 Fusion 的默认值。

### 5. 尺寸继承要有优先级，token 派生物要能检查漂移

Astryx 的 `useSize` 按“显式 prop → 最近 provider → 组件默认”解析尺寸，`null` 可截断继承；颜色使用一个语义 token 表达明暗模式，同时通过 `check:token-docs` 检查生成文档是否与定义一致。

依据：[SizeContext](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/SizeContext/SizeContext.ts#L22)、[theme tokens](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/core/src/theme/tokens.stylex.ts#L27)、[生成物检查入口](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/package.json#L60)。

**在 Fusion 中吸收：** 继续由现有密度与语义令牌统一控制尺寸，控件明确尺寸覆盖默认；不要直接新增第二套全局 SizeProvider。若维护 token 清单、控件图谱等派生文档，采用生成后 `--check` 的方式检测漂移。TDesign token 桥接的 computed style 检查继续保留，不能以文档同步代替运行样式证明。

### 6. 把反复出现的工程约定转成可执行规则

Astryx 提供包内 barrel import、物理方向属性、slot truthy/nullish 渲染等专门 lint 规则；包内导入规则用只可收敛的 baseline 接纳存量问题。它的测试充分性文档区分编译、DOM、浏览器、像素与可访问性树证据，并要求缺陷回归能观察到修复前的失败。

依据：[包内 barrel import](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/internal/eslint-plugin-astryx/no-internal-barrel-import.js#L5)、[物理属性规则](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/internal/eslint-plugin-astryx/no-physical-properties.js#L5)、[slot 规则接入](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/eslint.config.js#L958)、[测试充分性记录](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/docs/architecture/component-test-sufficiency.md#L61)。

**在 Fusion 中吸收：** 从已复发且能准确识别的违例出发，扩展现有页面与导入合同；依赖关系或 JSX 语义复杂时采用 AST 规则，避免宽泛正则误判。包内 barrel、RTL 与 slot 规则是否有实际收益需先核对 Fusion 用法，不直接整包引入。Astryx 的部分颜色规则只是 warning，物理属性检查仅覆盖 `stylex.create()`，页面模板中的内联样式不在同一覆盖范围；不能将其 lint 配置存在表述为所有模板均受强约束。

## CLI、MCP 与生成质量的关系

### 已核实的机制与边界

| 机制 | Astryx 实际实现 | 能解决与不能证明的事 |
| --- | --- | --- |
| 短入口与按需知识 | `generateCompressedIndex` 从命令元数据生成指引，包含模板工作流、样式规则和生成后自查；integration 附加指引有每包 8 行、每行 240 字符、每 app 合计 32 行的预算 | 降低找不到入口、指引过长和命令过时的风险；这些行数限制针对 integration 附加内容，不是整个代理文件。指引存在不证明模型每次执行 |
| 模板驱动的构建建议 | `build(query)` 返回 `build.kit`，包含 `start/pages/blocks/domain/frame/foundation`；无 query 返回工作流；结果不足时明确提示关键词搜索局限与浏览入口 | 提供已有骨架与组件组合，减少从零猜测。它不是自动生成并验收完整产品的模型调用 |
| MCP 按需查询 | docsite handler 注册 `search` 和 `get`，从生成的组件、文档、区块和模板 registry 返回摘要、props、用法及源码；较大主题提示按 section 获取 | 改善知识发现与上下文预算。本次核对的 handler 没有页面生成、代码检查或文案审查工具，不承担生成结果的强制验收 |
| 结构化诊断 | `doctor` 返回带 `id/status/message/fix` 的检查记录；`--built` 加入产物使用与 JSX 源码检查，指出裸元素、图标与自定义样式 | 能报告已实现的确定性违例；所核对的检查没有判断多余分标题、说明是否重复表达、中文是否自然的语义能力 |
| 分层评审 | 普通产品质量指南区分源码检查与完整产品评审；模板 rubric 有版本和分类分数，要求逐项证据与修复后重评 | 生成质量不等于编译或组件使用率。模板评分权重主要针对组件、图标、CSS、结构、元数据、图片与代码，不能当作中文产品文案质量分数 |

依据：[生成短指引与自查](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/foundation/agent-docs/agent-docs.mjs#L565)、[附加指引预算](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/assets/docs/tree/agent-guidance.doc.mjs#L53)、[模板工作流](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/foundation/agent-docs/agent-doc-state.mjs#L37)、[build API](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/api/build/build.mjs#L32)、[composition kit](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/api/build/kit/answer.mjs#L89)、[MCP search](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/apps/docsite/src/app/mcp/route.ts#L96)、[MCP get](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/apps/docsite/src/app/mcp/route.ts#L269)、[doctor 检查列表](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/api/doctor/doctor.mjs#L1987)、[JSX 检查](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/api/doctor/built-checks.mjs#L491)、[产品评审边界](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/assets/docs/is-my-code-good.doc.mjs#L54)、[模板评分](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/assets/docs/tree/template-grading-rubric.doc.mjs#L13)、[有证据的重评](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/assets/docs/tree/grade-template-with-agent.doc.mjs#L23)。

### 针对分标题和表述问题的建议

用户反馈：已有 Skill 与知识库约束，生成页面仍会出现大量分标题及不合适的表述。Fusion 的现行规范已经要求信息唯一归属；本机 lessons 的“表单不要重复解释实现边界”与“目录子视图不能重复页面标题”也已记录同类问题。因此改进重点是将现有要求接入生成与验收，而非继续堆叠同义提示。以下是实现建议，尚未新增命令、MCP、门禁或 Skill。

1. **先提供最小的页面上下文包。** 一个本地 CLI 查询入口按页面类型、独立/内嵌用途及目标文件，返回现有参考页面、共享组件用法、适用规范链接和本次需验证的合同。复用现有规范作为权威，不在工具里维护第二份规则正文；MCP 需要时只包装同一 API。修改已有页默认保留已有骨架，新页再选择页面配方。
2. **让页面配方表达内容归属。** 返回当前页已有的标题、描述、分区、字段标签和保存入口，以及哪些由宿主提供；单字段分区不再机械追加同名标题，内嵌表单默认由父级决定是否显示对象标题。分区必须组织实际不同的用户任务，不能因为有一个数据对象就新增一组标题与说明。配方不强制所有页面最多几个 h2。
3. **确定性规则由真实组合证明。** 对已知页面组合检查可见同名标题/说明数量、单字段重复命名、保存归属，并保留字段的可访问名称。静态分析适合检查宿主组件、结构和导入；跨组件、多语言或动态标题以真实父子组件渲染后的语义树为准。不能仅数源码 h2、查同一 i18n key 或按字数阈值判断多余内容。
4. **语义评审提出可核对的删除或改写。** 输出具体可见文本、所属位置、上层已表达的信息、用户决策是否需要它，以及建议原文/改文。区分确定性重复、实现术语泄漏与需要产品判断的表述；自动化语义意见默认作为待核对发现，保留权限、生效范围、风险说明和必要 label，不把模型评分或关键词黑名单直接当门禁。
5. **用真实失败用例评估机制。** 从近期重复标题、重复说明、内嵌双保存等修复里选择 2～3 个用例，以同一任务分别比较现有流程与工具辅助流程；固定模型、初始代码与验收口径，记录冗余信息、误删必要语义、任务完成和工具调用成本。有改善证据后再扩大强制范围；本次未运行这组实验。

优先顺序建议为“页面上下文查询 → 已知组合的内容合同 → 有证据的语义评审 → 按需增加 MCP 接入”。CLI/MCP 改变知识到达模型的方式；真正阻止复发依赖可执行的检查、组件默认值和实际生成用例上的验证。本次增加的研究记录不等于已经解决生成质量问题。

## 保留 TDesign 时直接复用 Astryx 的可行性

**源码与联调结论：integration 提供了复用 CLI 的接入点，尚不能将 Astryx 整套默认流程视为 TDesign 的现成适配器。** 未在核对的 CLI 与规范目录中发现 TDesign 专用适配。另用发布版 `@astryxdesign/cli@0.7.11` 在仓库外夹具完成最小 integration 联调：无 Core、无 TypeScript，登记一个组件、一个页面模板和一篇文档。实测边界与方案比较见[Astryx 与 TDesign 前端生成辅助方案调研](../proposals/astryx-tdesign-integration.md)。

- **可登记现有设计系统。** `AstryxIntegration` 支持 `components/templates/docs` 等贡献目录；组件描述的 `import` 可指向 integration 自己的导出，`replaces` 能有选择地接管 Core 身份，模板也支持替换。可先验证仓库内私有包的接入，不要求对外发布。对 Fusion，应描述现有 `components/ui` 与 `components/product/page.tsx` 的实际 API 和组合，而非绕过共享层让页面直接使用整套 `tdesign-react`。
- **发现能力不等于运行时换肤。** integration 登记的是组件、用法和模板，并不会自动把 Astryx 的组件 API、DOM、主题 token 或模板源码翻译为 TDesign。若完整采用 Astryx Core，需单独评估既有共享控件、主题、密度、焦点及专业组件的迁移，属于设计系统变更。
- **默认流程仍带 Core 假设。** 代理指引默认要求导入 Core reset/CSS；`build` 的 `FRAME/FOUNDATION` 固定包含 `AppShell/Layout/VStack/Heading` 等名字。integration 的附加指引不等于移除这些默认行为。CLI 的 Core peer 虽标为 optional，但 `component` 仍先执行 `requireCoreDir`，不能仅据依赖声明声称任意命令都能脱离 Core 使用；工具能解析 Core 也不等于浏览器必须渲染 Core 组件。
- **检查规则需按技术栈筛选。** 原有 `doctor --built` 会报告 `className`、原生元素和直接图标；Fusion 的 Tailwind、语义原生元素与 Lucide 使用有自己的共享层合同，不能把这些发现直接变成 Fusion 门禁。integration 的文档/props/导出一致性检查可优先评估，产品布局与文案验收继续由本项目承担。
- **官网 MCP 不自动发现本地包。** 已核对的 docsite MCP handler 导入站点生成的 registry；给 Fusion 安装一个 CLI integration，不会让远端 handler 读取本地共享组件。接入 MCP 需要本地服务或生成本项目 registry，并复用同一目录与 API。

依据：[integration manifest 类型](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/authoring/integration/type.ts#L16)、[组件导入与替换](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/authoring/doctypes/component/type.ts#L62)、[模板替换](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/assets/docs/tree/replace-a-core-template.doc.mjs#L41)、[固定构建基础组件](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/api/build/kit/signals.mjs#L60)、[CLI Core peer](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/package.json#L143)、[component 的 Core 前置解析](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/api/component/component.mjs#L341)、[integration 严格检查](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/packages/cli/clients/cli/commands/integration-check.doc.mjs#L13)、[MCP registry 入口](https://github.com/meta/astryx/blob/b01b7ee1c3596e5c1ea755ec3b7757b41c865f9c/apps/docsite/src/app/mcp/route.ts#L19)。

**联调补充：** 无 Core 时，`template --list`/`template <name>`、`docs`、`doctor integration validate`、`integration check`、`doctor integration templates/docs` 可用；`search` 只返回 CLI 自带文档，不返回本地 integration 组件；`component`、`build`、`doctor integration components` 因缺 Core 失败；`doctor --built` 会把 `<header>/<h1>/<p>/<main>` 判为应替换为 Astryx 组件；`init` 生成的代理指引要求 Core CSS 并禁止 Tailwind 工具类。薄 integration 可用于模板发现与文档检查，不能解决页面文案、分标题或运行时换肤。

优先验证一个薄 integration：选取现有配置页和目录页配方，登记必要的页面组件与共享控件，检查限定到该包时的查询结果、复制后构建、默认 Core 建议泄漏和指引冲突，再用已知重复标题用例比较生成质量。验证后再决定仅复用发现与模板能力、为默认策略做小范围上游扩展，或维护本地适配；当前证据不支持承诺开箱即用或全量替换 TDesign。

## 在 Fusion 中的落点

已将布局职责、滚动归属、分栏空间、领域逻辑拆分和验收边界补入[现行前端规范](../standards/console-frontend.md#布局职责与实现边界)。这些是后续实现的约束，本次没有完成全站迁移；inset 协议、尺寸 provider、新 lint 规则与单飞队列均未引入。

建议优先处理以下小范围切片，每个切片保留独立验证证据：

1. **Shell 与工作台的滚动职责。** 当前 `product-shell.tsx:307` 的 `main` 和 `product-content` 都有 `overflow-auto`。这是需结合页面状态核验的入口，不据源码直接断言双滚动缺陷；先选择一个全高编辑器，量取完整高度链、各层 `scrollHeight/clientHeight` 与实际滚轮位移，再确定应保留的宿主。
2. **固定助手后的空间预算。** 沿用现有 resizer 和 `PageColumn`，把 1024/1440/1920px 下的侧栏、助手、Inspector 与主内容宽度放在同一次真实组合验收中；超宽追加 2300px，短窗口覆盖 600px 与 400px 高度。窄分栏下操作应能到达，不能仅靠隐藏溢出来通过。
3. **从有重复的领域组合拆分。** 在实际出现重复查询编排、草稿生命周期或巨大页面控制器时提取 hook 和内容组件；外层负责标题、导航及保存，子组件负责字段和受控回调。维持服务端事实、URL、草稿和本机布局偏好的既有边界。
4. **为复发问题添加可识别原违例的检查。** 结构与导入边界用现有合同测试；几何、滚动与焦点用真实父子组合及 production CSS。新增检查应能在原问题实现上失败，不把“文件存在”“包含 class”作为行为验收。

不建议直接复制 Astryx 的 StyleX、内联 CSS、像素尺寸或外壳结构。Fusion 继续采用现有 React、Tailwind CSS v4、TDesign 视觉基线与共享交互权威；桌面范围、密度、侧栏下限和已确认的市场居中布局仍以现行规范为准。外部模板中的手机布局替换也不扩大 Fusion 的设备适配范围。
