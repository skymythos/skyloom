---
name: fusion-console-ui
description: 修改 Fusion Console（components/console/web）页面或共享 UI 时使用，提供参考页面、组件地图、修改层级判断与真实组合验收步骤。
---

# Fusion Console UI 指南

样式刻度、禁原生控件、禁移动断点、第三方 UI 导入边界和 CSS 层序已由 `pnpm --dir components/console/web check:ui` 自动门禁强制执行；本文只保留门禁无法判定的架构与体验判断。

## 1. 页面参考骨架（`components/console/web/src/`）

| 页面类型 | 参考页面 | 骨架 |
| --- | --- | --- |
| 列表页 | `pages/marketplace-page.tsx` | `PageFrame` → `PageHeader` → `PageToolbar`（`PageSearch`/`SelectControl`）→ `Table` → `CatalogPagination`；状态用 `PageState` |
| 配置页 | `pages/workspace-settings-page.tsx` | `PageFrame` → `PageColumn` → `PageHeader` → `PageSection` → `PageFormGrid` + `PageFormField`；最外层单一 `SaveButton` |
| 只读详情 | `pages/connector-personal-detail.tsx` | `PageSection` + `PageField` |
| 撑满高度编辑器 | `pages/fusion-agents/flow-editor-page.tsx` | `PageFrame variant="workbench"` |

页面新采用 `PageFrame` 时将其加入 `components/product/page-contract.test.ts` 的 `PAGE_FRAME_ADOPTERS`。

## 2. 修改层级判断

- **跨页共性问题**（role、焦点、默认间距、语义）：修改 `components/ui/` 或 `components/product/page.tsx` 并补充合同测试，不在单页打补丁覆盖。
- **同一信息/状态/保存动作只出现一次**：合并重复入口前列出所有出现位置，明确唯一归属。
- **URL 与筛选状态归属**：需要恢复或分享的已应用页签、筛选、排序、分页和搜索写入 URL；连续输入使用 `replace` 不污染历史栈，清空参数移除键；同一次更新构造最终 `URLSearchParams` 避免旧快照覆盖；非法查询参数安全回退。

## 3. 真实组合验收与桌面视口

- 页面测试渲染**真实父页面与真实子组件**（仅替换网络边界），覆盖正常、空态、筛选无结果、错误恢复、历史前进/后退和键盘焦点。
- 涉及视觉布局时用 `scripts/local-verify/`（`stack.sh` + `shoot.sh`）在 1024 / 1440 / 1920（超宽加 2300）桌面视口截屏并核对 `horizontalOverflow`；缺视口证据必须报告“桌面布局未验证”。
