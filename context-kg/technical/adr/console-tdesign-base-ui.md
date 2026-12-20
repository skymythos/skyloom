---
type: Architecture Decision
title: Console 通用基础控件采用 TDesign、对话保留 assistant-ui
description: 记录 tdesign-react 与 assistant-ui 的落位、CSS 分层与 token 桥接、主题双属性、原生元素加类名配方的适配取舍，以及 TDesign 浮层缺少焦点管理这一待补缺口。
tags: [console, frontend, tdesign, assistant-ui, design-system]
status: draft
updated: 2026-10-28
sources:
  - id: proposal
    resource: ../proposals/tdesign-console-migration.md
    title: 全站 TDesign 与 assistant-ui 统一前端技术方案
  - id: generative-ui
    resource: ../proposals/assistant-ui-generative-ui.md
    title: 保留 assistant-ui 的生成式 UI 接入方案
  - id: previous-design
    resource: console-frontend-design-system.md
    title: 原 shadcn/Radix 三层协作设计
  - id: chat-decision
    resource: console-chat-assistant-ui.md
    title: Console Chat 统一采用 assistant-ui
  - id: p0-evidence
    resource: ../../../components/console/web/fixtures/tdesign-migration/p0-findings.md
    title: P0 组合验证结果、ARIA 能力审计与浮层路线结论
  - id: overlay-focus
    resource: ../../../components/console/web/src/components/ui/overlay-focus.ts
    title: 自建浮层的焦点、Escape 层级与回焦管理
---

# 决策

2026-10-28 用户确认路线后，Console 自有前端的基础控件体系从仓库内 shadcn/Radix 原语切换为
`tdesign-react`；Agent 对话继续使用 `@assistant-ui/react`，不引入 `@tdesign-react/chat`，也不把后端切到
AI SDK / LocalRuntime / Assistant Cloud。Tailwind CSS v4 继续负责业务布局、语义文字与布局工具类；
Monaco、Plate、XYFlow、xterm、avatar 等专业组件保留并只适配外壳与主题。

本 ADR 只记录**已经落地的选择**。P0 与 P1 首个切片已实施并通过构建与浏览器验证；P2–P6 仍为未开始。

# 落地的技术选择

1. **依赖固定。** `tdesign-react` 固定 `1.18.5`（精确版本，不跟随官网 develop），
   `@assistant-ui/react` 保持 `0.15.31`（lock 内 core `0.3.31`）。React `19.2.8` 下实际编译通过。
2. **官方 CSS 单一入口 + 显式层序。** `styles.css` 只导入一次 `tdesign-react/dist/tdesign.css`
   （`layer(tdesign)`），层序由 `src/layers.css` 一次性声明为
   `properties < theme < base < tdesign < components < utilities`，并由 `main.tsx` 在 `styles.css` 之前加载。
   为什么不能把 `@layer tdesign;` 写进 `styles.css`：Vite/Rolldown 对 CSS `@import ... layer()` 的产出随入口
   而变，曾出现 tdesign 被排到 preflight(base) 之下，导致 preflight 的
   `*,{border:0 solid}` 与 `button,input,select,optgroup,textarea{background-color:#0000;border-radius:0;font:inherit}`
   整层抹掉 TDesign 的边框/底色/圆角/字号；也曾在独立探针入口把同一份 CSS emit 成未分层规则而掩盖该问题。
   修正后 production CSS 里 9524 条 `.t-` 规则全部位于 tdesign 层、未分层 0 条，且 `input.t-input`
   的 `display` 仍可被 `block` 这个 utility 覆盖，证明「preflight < TDesign < utilities」成立。
   不使用 `dist/reset.css`（无重置需求，且会污染业务基线）。
3. **token 桥接集中在 `styles.css` 一处未分层 `:root`。** 品牌色映射到 Fusion 的 `--accent`，
   正文/次要/禁用映射到 `--fg`/`--fg-2`/`--muted`，页面与容器底色映射到 `--canvas`/`--bg`，
   状态色映射到 `--danger`/`--success`/`--warning` 及其 soft 值。控件尺寸、字号、圆角直接引用
   Tailwind 密度刻度（`--spacing`/`--text-*`/`--radius-*`），因此 `data-density` 切换时 TDesign 控件同步缩放，
   不需要第二个密度开关，也不使用 `zoom`。字体桥接 `--td-font-family = var(--font-ui)`，
   避免 TDesign 的 `font:` shorthand 把控件字体换成 PingFang/Arial。
4. **主题只保留一个偏好源。** Fusion 的 `data-theme` 仍是偏好入口；同一次主题更新里同时写
   `theme-mode`（TDesign 唯一识别的根属性），两处都写在 `document.documentElement`，
   并在 `index.html` 首屏脚本里同样双写，避免先按浅色渲染再跳动。`--td-*` 的浅深值因此跟随 Fusion 主题。
5. **Button / Input / Textarea 采用「原生元素 + TDesign 类名配方」。** 不渲染 tdesign-react 的 React 包装组件，
   依据三条已复核证据：其 Button 在 `disabled` 时把标签切成 `<div>`（丢 button role 与原生 disabled）、
   children 被塞进 `.t-button__text`、且没有 `asChild`；其 Input 把 `className`/`id`/`aria-*` 落在
   `div.t-input__wrap`，原生输入是内层 `t-input__inner`，ref 还是 imperative handle；其 Textarea 的 ref 是
   `{currentElement,textareaElement}` 并把键盘事件改写成 `(value, context)`。
   这些都会破坏既有 DOM 语义、`<label htmlFor>`、焦点与 222 处受控 `onChange`。
   类名配方（`t-button t-button--theme-* t-button--variant-* t-size-*`、`t-input`、`t-textarea__inner`）
   让视觉仍由 TDesign 主题承担，同时 `Button asChild`、`buttonVariants()`、DOM ref、事件签名全部不变。
6. **数据驱动控件仍将渲染真正的 TDesign 组件。** Select/Combobox/MultiSelect/Dialog/Drawer/Table/Tabs 等
   在 P2–P4 使用 `tdesign-react` 组件加 adapter 迁移；本切片不涉及。
7. **生成式 UI 沿用 assistant-ui 原生 Part。** 在 `components/assistant-ui/` 原位新增集中式 Part 渲染入口
   （`AssistantParts`），不建立第二套 Runtime；`parts` 未传时行为与迁移前完全一致，五个入口按需显式声明
   `hostCovers`，避免宿主卡片与原生 Part 双重展示。动态组件树走版本化只读 Envelope + 受控目录 V1。

# P2 首批落地（2026-10-29）

按「行为/ARIA 留 Radix、TDesign 供视觉」的路线，P2 首批只做两件可验证的事，不换组件实现：

1. **选择器家族与控制圆角/高度对齐。** `SelectTrigger`、`SelectContent`、`ComboboxControl` 触发器与内容面板
   的圆角从 `rounded-xl` 收敛到 `rounded-lg`（= `--radius-lg` = 桥接后的 `--td-radius-default`），
   与已经迁移到 `t-input` 的 Input/Textarea 一致；`ghost` 变体的 `rounded-full` 保留。
   矩阵断言选择器触发器与 `input.t-input` 的 `border-radius`、`height` 相同
   （compact 7px / 32.39px，comfortable 8px / 36px）。
2. **Dialog 默认初始焦点包含选择器触发器。** 原默认选择器 `input, select, textarea` 不含 `role="combobox"`，
   以筛选器开头的对话框会把初始焦点落到关闭按钮；现补 `[data-slot="select-trigger"]` 与
   `[data-slot="combobox-trigger"]`，符合「打开即可操作」的既有意图。契约测试与浏览器矩阵都已断言。

同时建立了 `fixtures/tdesign-migration/overlay-matrix-browser.mjs`：用真实 `Dialog`/`Drawer`/`SelectControl`
在 production 构建上跑 6 视口（含 1440×600/400 短窗口）× 4 主题密度的交互矩阵，覆盖真实滚轮位移、
逐层 Escape、回焦链、受控拒绝、z-index 层级、滚动锁释放与桌面几何。结果全部通过、`pageerror` 为 0。

### P2 第二批（控件 token 收敛门禁）

新增 `fixtures/tdesign-migration/control-gallery-browser.mjs`：把 19 类真实共享控件放在同一页，
在 production CSS 下测量 computed 圆角/高度/字体族，按「控件 `--td-radius-default`、
中面板 `--td-radius-large`、大容器 `--td-radius-extra`、胶囊 `--td-radius-round`、
表格直角」的语义刻度断言，4 组主题×密度全部通过。据此修掉三处漂移：
`TooltipContent`、`MultiSelect` 容器与候选项、`RadioGroupChoice` 的 `rounded-md` 统一到 `rounded-lg`。
控件高度同时断言等于 `--td-comp-size-m`（compact 32.3906px、comfortable 36px）。

### P2 第三批（G1 就绪 + 反馈收口 + 窄容器）

1. **工具卡只读详情槽。** `ToolCardProps.detail` 与 `AssistantPartsConfig.toolDetail` 让宿主把既有
   「加载完整输出」等只读详情挂进 TDesign 卡；卡片仍无执行回调。这样 G1 接线不会丢能力，
   实际接线仍待 Task 详情页具备浏览器夹具后执行。
2. **反馈出口收口。** `lib/query-feedback.ts` 不再直接 import `sonner`，改从 `components/ui/sonner.tsx`
   重新导出的 `toast` 取用；`feedback-boundary.test.ts` 把允许名单收紧到只有该文件，
   为将来换成 TDesign Message/Notification 留下单一改动点。
3. **验收面扩展。** 浮层矩阵新增 360px 窄容器（模拟窄 Sidecar）场景 2 组；控件画廊从 19 类扩到 22 类
   （上传区/空状态/表格容器）。两项全绿。

**仍未做**：SessionTimeline / Workspace Chat 的 G1 接线（缺少 Task 详情浏览器验收能力）、
G2 持久载体、其余页面族的 P4–P6 推广与 P6 依赖归零清单。

# 未关闭的风险与后果

**交互型浮层与选择器不迁移到 TDesign 组件，交互与 ARIA 权威留在原生 + Radix。**
审计固定版本得到硬证据：`tdesign-react@1.18.5` 的整个 `es/` 构建只有 8 处 `role:`（slider/img/button/switch/label），
**`aria-*` 为 0 处**，Dialog/Drawer/Popup/Select 无任何 role 或 aria；实测 DOM 里 `.t-dialog` 没有
`role="dialog"`/`aria-modal`/`aria-labelledby`，`.t-select` 没有 `role="combobox"`/`listbox`/`option`。
同时它也没有 focus trap、关闭后不回焦、`closeOnEscKeydown`/`closeOnOverlayClick` 默认假值（只有滚动锁可用）。
对照 `@radix-ui/react-dialog` 提供 `role="dialog"`、`aria-modal`、`aria-labelledby`/`aria-describedby`、
focus trap、回焦、Escape 分层与滚动锁。整棵换成 TDesign 会同时丢掉对话框语义、组合框语义、焦点陷阱与回焦，
违反 Console 前端规范与质量门禁的「语义 role、键盘、焦点与受控状态」。

因此在 TDesign 版能提供等价辅助技术合同之前，**Dialog / Drawer / Select / Popup / Dropdown / Menu / Tabs / Tooltip
保留现有共享实现作为交互与 ARIA 权威**；TDesign 承担视觉基线。因为 token 桥接方向是 Fusion → TDesign
（`--td-*` 从 Fusion 语义色与 Tailwind 刻度派生），两套外观本来就同源；需要收敛视觉差异时改共享 recipe 或
token，不换组件实现。`components/ui/overlay-focus.ts` 已实现焦点移入、Tab 循环、按序回焦、最顶层独占 Escape、
尊重 `closeDisabled`，供自建浮层或将来确需 TDesign 浮层的场景使用；现有 Radix 浮层不依赖它。

被否决的替代方案：在 TDesign 组件外层再补 role/aria/focus 适配层。等价于重写 Radix 已提供的能力，
还要依赖 TDesign 私有 DOM 结构，与「不依赖 `.t-*` 私有层级做补丁」的约束冲突，收益为负。

**与方案 §5.2/§7 的偏差**：方案表格按「家族整体换成 TDesign 组件」书写，并把 focus trap/滚动锁交给库；
实测后按上一条收敛为「TDesign 提供视觉基线，行为/ARIA 保留」。方案正文由方案维护者后续修订，
本 ADR 记录实际落地的选择。

**动态生成式 UI（G2）暂停生产接入。** 现有持久载体（`tool.activity` 载荷仅 `callId/toolName/status/durationMs`
且 ≤2048 字节、`DisallowUnknownFields`；会话读模型只有 `Text`；全仓无 `catalogVersion`/artifact 表）
无法保存 spec 与目录版本，动态 UI 历史回放不可重建。目录、校验、稳定身份与降级合同已实现并可验证，
但只有在宿主能提供已持久 spec 时才可挂载。需要的最小协议扩展另行评审。

**视觉基线变化是有意的。** 按钮从胶囊改为 TDesign 圆角与内边距，禁用态用 TDesign 禁用色，
输入框边框/圆角/焦点环来自 TDesign token。尚未完成全站视觉回归与 P4 页面族验收。

# 未采用方案

- 继续只扩展仓库内 shadcn/Radix 原语：不满足用户此次统一采用 TDesign 的决定。
- `@tdesign-react/chat`：其 Web Components slot 用独立 React root 渲染，不继承父树 Context，
  且会取代现有 assistant-ui 决策；不作为聊天呈现目标。
- 在生成式 UI 中反射全部 TDesign 导出或让模型声明 source/revision：权限与稳定身份必须由宿主绑定。

# 验收边界

已执行：`pnpm check`、`pnpm build`、全量 Vitest（499 文件 / 4786 测试）、production 构建的 TDesign 探针
（1024/1440/1920/2300 × 深浅主题 × 两种密度，记录 computed style、横向溢出、浮层逐层关闭、滚动锁释放、
页面错误），以及真实页面回归 `fixtures/workspace-chat-browser.mjs`（production 预览 + `/api/v1/**` 网络夹具，
6 组布局含 1440×600/400 短高度，逐字符输入与 IME 焦点身份稳定，pageErrors/failures/rejectedWrites 全 0）。

未执行：真实控制面/数据库/认证/持久化/模型输出的 E2E；网络夹具下的页面结构与 CSS 可信但后台行为不可信；
鼠标滚轮在候选列表内的真实滚动位移；窄 Sidecar 容器。
