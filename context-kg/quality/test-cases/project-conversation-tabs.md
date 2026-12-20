---
type: Test Case
title: Projects 会话标签工作区
description: 验证固定主会话、Thread 全宽标签、完整草稿和后台执行状态的独立生命周期。
tags: [projects, skybot, thread, tabs, regression]
status: stable
updated: 2026-11-08
sources:
  - resource: ../../../components/console/web/src/pages/workspace-chat-page.test.tsx
    title: 真实主子会话组合回归
  - resource: ../../../components/console/web/src/components/use-project-conversation-tabs.test.tsx
    title: 标签状态与作用域回归
---

# Projects 会话标签工作区

## 交互合同

用户于 2026-11-01 确认：项目主会话固定在第一个标签且不可关闭，其余 Thread 为可关闭的独立标签。激活的会话占用完整聊天区域，替代主会话与 Thread 左右并排。文件工具与执行详情仍可按需打开。

标签关闭只移除本地打开状态；不取消任务、不归档 Thread、不清理环境。当前项目内保留已访问的聊天实例，重开可继续编辑文字、附件和文件引用。离开项目后，文字草稿沿用 Shell 内存存储的生命周期；页面刷新只恢复打开的标签 ID，附件和正文不写入浏览器持久化存储。

主标签采用项目身份，第一次发送并绑定实际主会话 ID 不重建独立讨论。打开状态按用户、Workspace、执行环境与项目隔离；深链和每个已恢复标签仍须通过权威元数据与会话的作用域核验。

## 验收矩阵

准备一个有主会话、运行中 Thread、空闲 Thread、无父会话讨论及只读历史的项目。各聊天具有足够长历史和独立未发送草稿，仅替换网络边界。

| ID | 步骤 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| PROJECT-TABS-01 | 从 Threads 管理和历史消息打开多个 Thread，再切回主会话 | 主标签始终第一且无关闭；每次只有激活面板可交互；各历史、DOM、草稿与滚动保持 | 页面、标签组件、浏览器 |
| PROJECT-TABS-02 | 关闭激活/后台标签、Delete 关闭，再从管理重开 | 回到相邻标签；文字、附件与引用保持；无停止/归档/清理写请求 | 状态 hook、页面、浏览器 |
| PROJECT-TABS-03 | 鼠标或键盘选择标签，再单次前后退；刷新、打开旧 panel/thread 和直接子会话深链；父级延迟或拒绝选择后重试 | 每次激活仅写一条历史，单次后退回到上一目标；拒绝后可重试且快速切换不被锁住；打开 ID 恢复；URL 始终以主会话为 conversation、子会话为 thread；归一前不暴露即将重建的输入器 | 标签组件、状态 hook、页面、浏览器 |
| PROJECT-TABS-04 | 更换用户、Workspace、环境或项目；恢复错误/外域 ID | 标签不串用；错误元数据和旧 parent 缓存不进入聊天；独立无 parent 讨论仅在 tabbed 模式例外 | 状态 hook、详情回归 |
| PROJECT-TABS-05 | 无主会话时打开独立讨论，再首次绑定主会话 | 主标签稳定，讨论 DOM、草稿与焦点不丢失 | 详情回归、页面 |
| PROJECT-TABS-06 | 打开 Portal 后切标签；后台会话重新准备 | 隐藏面板 inert，浮层退出且不抢标签栏/当前草稿焦点；未就绪仍阻止发送 | InteractionScope、页面 |
| PROJECT-TABS-07 | 四档桌面与多标签溢出；方向键/Home/End/Delete、真实横向滚轮 | 主会话可达，标签栏局部滚动；页面不横向溢出；关闭正确回焦 | 标签组件、浏览器 |
| PROJECT-TABS-08 | 在激活 Thread 输入并发送到纯 mock API | 恰好一次请求到该 Thread；后台与主会话均不误发送 | 页面、浏览器正对照 |
| PROJECT-TABS-09 | 隐藏标签持续收到更新，再重新激活 | 后台不测量消息几何、不跟随滚动、不转移焦点；头像过渡后不再申请动画帧；激活恢复，业务状态不暂停 | chat-message-stream.test.tsx、agent-avatar.test.tsx |
| PROJECT-TABS-10 | 停在底部接收更新，再滚动阅读历史 | 底部直接标记最后一条，不扫描消息矩形；历史阅读仍定位正确 | chat-message-stream.test.tsx、长历史浏览器对照 |

## 覆盖状态

2026-11-08：将路由提交延迟下的指针 `mousedown → focus` 双通知修复适配到当前主线。修复前同一组件回归 11 项中 4 项失败，修复后 11 项及相关状态、Thread 详情、真实聊天页面组合共 328 项通过，组件行覆盖率 100%。当前 production 编译产物通过 9 组隔离 HTTP/SSE 浏览器回归，覆盖鼠标及键盘单次历史跳转、单次前后退、草稿 DOM、关闭重开、多标签真实横向滚轮、1024/1440/1920/2300 四档及 600/400 短窗；无页面错误和业务写请求。映射见[标签组件回归](../../../components/console/web/src/components/project-conversation-tabs.test.tsx)。独立 production 编译通过；后续移除并行批量删除测试中不受支持的两个查询参数后，其 6 项回归、完整 Console 检查与 production 构建均通过。本轮未验证部署与真实模型。

2026-11-01：上述合同对应的组件与真实页面回归已验证。相关用例最终共358项：整组350项通过后，仅对后续变更的头像7项与消息流12项重新执行，后者替代原11项。类型检查与production build通过；改动运行代码180行中175行覆盖，diff-cover 97.22%，门槛80%。

真实production浏览器完成1024、1440、1920、2300四档视图，1024/2300两档14标签真实横向滚轮，以及1440显式mock发送正对照，共7项全部通过。每次仅一个可见输入器，主/子面板填满项目工作区；切换及关闭重开保持同编辑器DOM、草稿、历史滚动，旧深链/前后退/刷新和后台事件不改错激活目标。无页面错误、无生命周期写入；唯一显式发送恰好到激活的空闲Thread。

主会话与Thread在1440分别复跑ready→preparing→ready；Thread另跑原生IME与健康复查，均0业务写入、0页面错误，中文提交后选区仍在原编辑器且可正确续写。复跑入口为[正式焦点夹具](../../../components/console/web/fixtures/workspace-chat-health-focus-browser.mjs)，使用`EMPTY_PREPARED=1 PREPARE_TRANSITION=1 VIEWPORT_WIDTH=1440`，Thread加`THREAD_INPUT=1`；IME检查不设置`PREPARE_TRANSITION`。详见[草稿焦点合同](skybot-composer-focus.md)。

构建指纹、前后截图、请求计数和逐步骤条件时序保存在本地忽略的`.fusion/local-verify/project-thread-tabs/`，最终汇总为`final-build6-summary.json`；正式焦点报告位于`output/playwright/workspace-chat/tabs-build6-*`。长历史与持续usage的1920等价对照确认底部几何扫描优化有效，单次采样不作为性能benchmark。真实登录、模型执行与部署后认证现场仍须单独验收；这些隔离夹具不表示实际服务已更新。
