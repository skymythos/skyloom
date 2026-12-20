---
type: Code Design Standard
title: Console 前端工程与验收规范
description: 规定 Console 自动化门禁之外的布局归属、URL 与草稿状态所有权、选择器模态行为与真实桌面组合验收边界。
tags: [console, frontend, ui, ux, 布局, URL, 状态, 浮层]
status: stable
updated: 2026-12-08
---

# Console 前端工程与验收规范

静态样式刻度、禁用原生交互控件、禁用移动断点、禁止新增业务 CSS、TDesign 层序及 `@radix-ui`/`tdesign-react`/`sonner` 导入边界由 `pnpm --dir components/console/web check:ui` 与合同测试强制执行。本文仅保留门禁无法捕捉的架构与体验判断：

## 布局、信息层级与保存归属

- **仅桌面端**：只设计、实现和验收桌面视口（1024 / 1440 / 1920，超宽加 2300）；侧栏保持 SkyBot 统一最小宽度（`shell-sidebar-resizer.tsx`），不在单页缩窄。
- **信息唯一与保存归属**：同一配置正文只保留一组对象标题与说明；同一配置页草稿由最外层单一 `SaveButton` + `useSettingsMutation` 提交，内嵌子表单仅更新草稿；批量/分步提交仅在全部成功后报成功。
- **高度与滚动链**：撑满高度页面沿 Shell → 页面 → 分栏 → 内容区传递有限高度，各独立内容区明确唯一滚动宿主，不叠加无职责区分的 `overflow-auto`。

## URL 与状态归属

- **稳定地址**：URL 保存资源身份、必要查询作用域、版本/消息锚点，以及需恢复或分享的已应用页签、筛选、排序、分页和搜索条件；非法查询参数安全回退，不传给后端。
- **唯一所有者与历史策略**：不把 URL 只在挂载时读一次后与本地状态分裂；连续搜索输入用 `replace` 更新 URL（清空时移除键），明确资源导航才新增历史；同一次动作修改多个参数时一次构造最终 `URLSearchParams`，保留无关查询参数不被旧快照覆盖。
- **草稿与生命周期**：正文、表单和临时开关归局部草稿，密钥不进 URL 或持久化草稿；作用域销毁或切换用户/工作区时清理并失效迟到回调。

## 选择器与嵌套浮层行为

- **行为权威**：TDesign 仅提供视觉基线；Dialog、Drawer、Select、Popup、Menu、Tabs、Tooltip 由仓库内原生/Radix 共享实现承担 ARIA、焦点与键盘关闭合同。
- **值选择 vs 信息面板**：含分组/多控件的值选择用 `SelectionPopover`（继承父模态上下文与可用高度 `*-content-available-height`），非模态信息面板用 `Popover`。
- **焦点与关闭**：搜索面板打开即可输入；Escape 逐层关闭且尊重 `preventDefault()`；受控 Combobox 仅在 `open` 实际变为 `false` 后清理搜索词。

## 真实组合验收

- 页面测试渲染**真实父页面与真实子组件**（仅替换网络边界），覆盖正常、空态、筛选无结果（含一键清除）、错误重试、历史前进/后退与键盘焦点。
- 布局变更需用真实浏览器验证 1024/1440/1920 视口与 `horizontalOverflow`；缺任一档证据必须明示“未验证”。
