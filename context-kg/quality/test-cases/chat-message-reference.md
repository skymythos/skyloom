---
type: Test Case
title: SkyBot 消息引用验收
description: 覆盖逐条悬浮操作、同会话来源快照、发送恢复、主会话及 Thread 草稿隔离与桌面几何验收。
tags: [skybot, chat, reference, regression]
status: stable
updated: 2026-12-02
sources:
  - id: requirement
    resource: ../../technical/chat-message-reference.md
    title: 消息引用合同
---

# SkyBot 消息引用验收

准备同一项目的主会话与独立 Thread，各有已持久用户和助手消息，以及失败 Turn、运行中主会话和无权来源。前端组合测试保留真实组件，只替换网络边界；权限、持久化及执行输入由后端测试独立验证。

| ID | 输入与步骤 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| CHATREF-01 | 用户与助手消息间移动鼠标，移入按钮后移开；键盘打开更多菜单 | 仅当前消息显示，用户左侧/助手右侧垂直居中，布局不抖动；菜单可用，Escape 回焦 | 操作组件测试、production 浏览器脚本 |
| CHATREF-02 | 复制 Markdown；模拟剪贴板拒绝后重试；存在多个 Trace ID | 原 Markdown 不失真；成功/失败有反馈；Trace ID 去重 | 操作组件测试、production 浏览器脚本 |
| CHATREF-03 | 已有正文时引用、替换、取消、定位并发送 | 保留正文，只选一条；定位真实来源；请求只传来源 ID；已发卡片显示服务端快照 | 页面组合测试、HTTP 合同、production 浏览器脚本 |
| CHATREF-04 | 发送失败后重发；已落库失败 Turn 重试及编辑重发；服务端拒绝来源 | 草稿和引用保留，传输重试复用幂等身份，执行重试沿用原快照；无效来源有明确恢复提示 | 页面组合测试、后端引用测试 |
| CHATREF-05 | 主会话与 Thread 各选引用及输入正文，来回切换；旧请求返回 | 草稿分别保存；旧响应仅处理原作用域，不能清理后来选择的引用 | 草稿 hook 测试、页面组合测试、production 浏览器脚本 |
| CHATREF-06 | 当前用户请求跨会话、缺失、系统或超长 Unicode 来源；重复请求 | 非法来源不创建新消息或执行；快照有界且 UTF-8 有效，幂等请求复用快照 | 控制面与 runner 引用测试 |
| CHATREF-07 | 普通执行、主会话持续输入及重试进入模型 | 真实执行输入含冻结快照，标为低可信材料；不改变任务及审批身份 | 控制面与 runner 引用测试 |
| CHATREF-08 | 明暗主题及 1024/1440/1920/2300 桌面宽度下操作 | 无页面横向溢出；正文、表格、代码保持默认 13px 字号一致；操作仍居中且在消息内可达 | production 浏览器脚本 |

自动化入口：

- [正式页面组合](../../../components/console/web/src/pages/workspace-chat-page.test.tsx)、[草稿隔离](../../../components/console/web/src/components/use-chat-message-reference.test.tsx)、[HTTP 合同](../../../components/console/web/src/lib/http-api-contract.test.ts)。
- [操作组件](../../../components/console/web/src/components/chat-message-reference-actions.test.tsx)、[引用卡片](../../../components/console/web/src/components/chat-message-reference.test.tsx)。
- [控制面来源及执行输入](../../../components/control-plane/internal/bot/chat/message_reference_test.go)、[runner 持久化](../../../components/agent-runner/internal/agentconversation/message_reference_test.go)。
- [production 浏览器脚本](../../../components/console/web/fixtures/chat-message-reference/verify.mjs)：受控 HTTP fixture，报告与截图位于本地 `.fusion/local-verify/message-reference-implementation/browser/`。

2026-11-03 本地 production 浏览器的引用发送/恢复、主会话及 Thread 隔离、两主题 × 四桌面宽度已通过。前端及后端完整门禁以本次交付的执行结果为准；这些测试不证明已部署或完成真实账号/模型业务验收。
