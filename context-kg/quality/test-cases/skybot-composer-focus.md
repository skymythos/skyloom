---
type: Test Case
title: SkyBot 草稿焦点与中文组合输入
description: 验证主会话与 Thread 在原生组合输入、资源重新准备和并行边界变化时保持草稿、选区与严格发送准入。
tags: [skybot, chat, focus, ime, regression]
status: stable
updated: 2026-11-01
sources:
  - resource: ../../technical/standards/console-frontend.md
    title: 输入与真实组合验收合同
  - resource: ../../../components/console/web/src/pages/workspace-chat-page.test.tsx
    title: 主会话和 Thread 真实页面回归
  - resource: ../../../components/console/web/fixtures/workspace-chat-health-focus-browser.mjs
    title: 正式构建浏览器验收
---

# SkyBot 草稿焦点与中文组合输入

## 范围与前置条件

适用项目固定主会话、空的 `chat-prepared-*` 会话及激活的 Thread 标签。浏览器加载真实 production bundle，仅替换网络边界。先验证输入可编辑、无 hidden/inert 祖先、输入非空后发送可用，以及列表信封和状态通知协议有效。未达到这些前置时不能把焦点检查的绿色结果当作通过。

只点击输入框一次；后续使用原生键盘与 CDP composition，不逐段重新聚焦。不发送消息、启动任务或读写真实业务数据。记录 DOM 身份、activeElement、原生 Selection、正文、执行控件和请求计数。

## 回归矩阵

| ID | 步骤与边界 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| COMPOSER-FOCUS-01 | 空会话和已有消息主会话连续输入，期间刷新会话快照 | 原输入节点、焦点、选区和草稿保持，无自动发送 | workspace-chat-page.test.tsx |
| COMPOSER-FOCUS-02 | 已有正文后连续提交多段中文组合输入，再立即续写 | commit 后选区仍在原编辑器，下一段追加在光标位置；不抛 Slate DOM point 错误，不插到开头 | chat-inline-editor.test.tsx、真实浏览器 |
| COMPOSER-FOCUS-03 | 同一会话 ready→preparing→ready，准备期间续写并按 Enter | 仅保留草稿交互；按钮、文件和 Portal 不可执行；恢复后原位可发送，无自动发送 | session-preparation-draft.test.tsx、workspace-chat-page.test.tsx、浏览器 PREPARE_TRANSITION |
| COMPOSER-FOCUS-04 | 首次准备、失败、读错误、停用，或用户/Workspace/环境/会话变化 | 不继承旧 ready；必须重新确认当前作用域，才开放对应工作台 | session-preparation-draft.test.tsx、原环境门禁回归 |
| COMPOSER-FOCUS-05 | 主会话和 Thread 同时复查，分别激活并连续输入 | 另一个软边界不把焦点抢到状态页；硬门禁与执行阻塞保留 | interaction-boundary.test.tsx、Thread 浏览器 |

## 覆盖状态与证据

2026-11-01 已取得修复前的原生失焦与中文选区丢失证据；上述五项的本地回归均 verified。组件与页面共 236 项测试通过，类型检查和 production 构建通过。原生浏览器分别完成三档宽度的 9 项中文输入矩阵、主/Thread 四档宽度的 8 项准备状态转换，以及健康过期期间中文续写。

正式脚本复跑使用 `EMPTY_PREPARED=1 PREPARE_TRANSITION=1 VIEWPORT_WIDTH=1440`；`THREAD_INPUT=1` 验证激活的 Thread 标签。默认模式验证健康复查与中文输入，通知以真实 SSE、列表以当前信封格式注入。脚本输出位于本地忽略的 `output/playwright/workspace-chat/`；临时诊断放 `.fusion/local-verify/project-composer-focus/`，不提交截图、日志或用户数据。

浏览器至少覆盖 1024、1440、1920 桌面宽度。不能只检查 activeElement：中文选区可能已经清空，后续输入会插到开头。真实登录用户现场与部署后效果另行验证；夹具不证明已更新实际服务。

2026-11-01 标签布局完成后，正式夹具已将输入范围限定到激活的tabpanel，并将聊天通知改为持续SSE，避免立即EOF导致虚假重连风暴。最新版构建在1440复跑主/Thread准备转换两项，以及Thread健康复查与原生IME一项，全部通过；原编辑器、焦点、草稿和中文提交选区保留，0业务写入、0页面异常。此处新证据对应当前标签布局，前述9项/8项矩阵为布局改版前的焦点修复证据。
