---
type: Test Case
title: InBox 跨来源事项与后续跟进
description: 验证四类工作来源的待处理发现、原动作、稳定分页、异步回执归属及桌面工作台。
tags: [console, inbox, skybot, assistant, task, automation]
status: stable
updated: 2026-10-27
sources:
  - id: inbox-page
    resource: ../../../components/console/web/src/pages/coordination-inbox-page.tsx
  - id: inbox-contract
    resource: ../../../contracts/agentconversation/v1/inbox.go
---

# InBox 跨来源事项与后续跟进

目标：用户在一个工作台发现需要自己决定的事项，复用原问题、授权、验收及恢复入口，决定后继续查看来源真实状态。

## 前置条件与范围

- 已登录用户有目标 Workspace 权限；不同 owner/workspace 的来源不得混入。
- 原生来源包括 SkyBot/Assistant 问题、动作提案、ACP 工具权限及每会话最新失败轮次。Task 与 Automation 保留原查询、版本、幂等和执行模型。
- 跨存储集合是部分覆盖，不声称精确全集总数。来源/类型在可支持的接口中先过滤；队列页过滤后仍有续页时不能宣布无待办。
- 跟进只在当前浏览器按用户和 Workspace 保存来源引用，最多 50 项；执行状态每次回读，不形成第二套工作状态。

## 验收矩阵

| ID | 步骤或输入 | 预期结果 | 自动化映射与状态 |
| --- | --- | --- | --- |
| INBOX-01 | 两名 owner、两个 Workspace；其中一条来源不可读 | 权限隔离；可读来源保留，不可读来源明确提示；不把缺失来源当空或完成 | `chat/inbox_*test.go`、`agentconversation/inbox_test.go`、前端页面/API测试；verified |
| INBOX-02 | SkyBot 结构化提问、Assistant 原生问题、ACP 权限、动作提案、Task WorkNode 问题、Automation 审批、Task 验收 | 使用原 question/turn/request/option ID、revision、attempt、executionGeneration、幂等合同；需要补配置的提案返回原工作 | 前端页面测试、原领域动作测试；verified（接口/组件），真实模型业务闭环未验证 |
| INBOX-03 | 同秒不同小数精度与时区偏移；多于一页；第一源页无当前用户问题 | 稳定 keyset 无重复/漏失；后续来源页可继续收集；不展示伪全集总数或误报清空 | Runner/PG 回归、前端 API/页面测试；verified |
| INBOX-04 | A 的提交直接迟到，或先 accepted 再轮询 confirmed；用户已切到 B | 回执仍关联 A；自动跟进 A，不误跟进 B；未确认写入先回读，不产生重复原副作用 | 前端页面/InteractionSurface 测试；verified |
| INBOX-05 | 未回答事项的源轮次已完成；回答后新轮次 running；删除或撤权；旧异常被新轮次替代 | 原事项 pending/resolved 与会话最新轮次分开；缺失为未确认；旧异常保留原失败原因，不借用新错误或显示已提交 | 前端跟进/页面测试、Runner/PG refs 回归；verified |
| INBOX-06 | 输入问题或验收理由后切换 A/B、关闭重开；键盘 Enter 选中并关闭详情 | 草稿保留；焦点回原事项，原事项消失则回搜索；列表与操作可达 | 页面测试与 production 浏览器夹具；verified |
| INBOX-07 | 1024/1440/1920/2300 桌面，非空、详情、空、来源失败 | 一组紧凑列表和选中详情；无重复状态导航、页面横向溢出或不可达核心动作 | `fixtures/coordination-inbox-browser.mjs`；最终证据见输出 README |

## 执行入口与证据

- [页面与交互回归](../../../components/console/web/src/pages/coordination-inbox-page.test.tsx)
- [来源适配回归](../../../components/console/web/src/api/coordination.test.ts)
- [跟进引用回归](../../../components/console/web/src/lib/inbox-followup.test.ts)
- [桌面浏览器脚本](../../../components/console/web/fixtures/coordination-inbox-browser.mjs)
- 本地证据：`output/playwright/coordination-inbox/`，后端命令、改动行覆盖及隔离 PG 结果在其 `backend/README.md`。

代码、真实隔离 PG 与 Runner 测试、production CSS 浏览器夹具分别构成证据；浏览器夹具不证明目标环境已部署、真实身份跨环境集成或真实模型执行。
