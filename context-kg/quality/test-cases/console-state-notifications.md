---
type: Test Case
title: Console 状态通知与恢复
description: 定义 SkyBot 通知驱动刷新、持久版本、权限和正文等待的回归场景，区分本地验证与正式业务验收。
tags: [skybot, sse, regression, recovery, postgres, sqlite]
status: stable
updated: 2026-10-26
sources:
  - id: requirement
    resource: ../../technical/proposals/skybot-state-notification-pull.md
    title: 通知与 Pull 合同
  - id: frontend-tests
    resource: ../../../components/console/web/src/components/console-state-provider.test.tsx
    title: 真实 React Query 和作用域组合回归
  - id: postgres-tests
    resource: ../../../components/control-plane/internal/notification/postgres_test.go
    title: 真实隔离 PostgreSQL 通知恢复
  - id: runner-tests
    resource: ../../../components/agent-runner/internal/agentconversation/state_changes_test.go
    title: SQLite 状态水位与事务
  - id: transport-tests
    resource: ../../../components/control-plane/internal/transport/httpapi/consolestate/handler_test.go
    title: SSE 恢复游标与身份撤销
---

# Console 状态通知与恢复

## 范围、前置条件与输入

适用 SkyBot Shell、侧栏、主聊天、Thread 工作面及隐藏助手。使用当前源码、真实 React Query、独立 PostgreSQL 16 和真实 SQLite；外部 Provider/原生模型可用替身，不能据此证明真实执行能力。Go 集成测试必须设置指向测试实例的 `FUSION_TEST_DATABASE_URL`，由 pgtest 为每个用例创建隔离数据库，不能省略后把 SKIP 当通过。

生产浏览器使用已提交验收夹具的 production bundle。其组件与查询实现是真实代码，fetch 是受控边界，浏览器时间可加速；该证据只支持请求与生命周期合同。

## 回归矩阵

| ID | 步骤与边界 | 预期结果 | 自动化映射 |
| --- | --- | --- | --- |
| STATE-01 | 完成 hydration 后推进5分钟；期间只有心跳与正常轮换 | 已迁移业务 GET 为0，环境只有一个用户级缓存键 | ConsoleStateProvider、浏览器夹具 |
| STATE-02 | 同key同时挂多个真实组件，200ms内发100条topic变化 | 一次在途Pull；通知发生于读取期间时尾部补拉，最终值收敛 | ConsoleStateProvider |
| STATE-03 | epoch改变但版本号相同；ready带失效topics；resync同时降级mode | 补拉受影响数据，模式立即生效，游标不提前确认未覆盖topic | Provider + consolestate handler |
| STATE-04 | PG A写入、B连接订阅；回滚、漏NOTIFY、终止LISTEN、重启 | 只看已提交状态；断线和定时版本对账恢复，普通重启epoch不变 | notification postgres_test |
| STATE-05 | 用户A/B同Workspace；撤权、切账号/Workspace、空身份完成登录、旧GET稍后返回200或401、同用户切Workspace时环境GET在途 | 私人版本不串用户；清缓存后旧响应不可复活，新主体查询不被旧cleanup删除 | Provider + handler + PG |
| STATE-06 | SQLite更新/回滚、普通重启、8个watch并发、旧generation提交后接管且没有后续写入 | 版本与业务同事务；当前代次完整基线恢复全部变化，token不推进目录版本 | state_changes 与 CP agent_state_changes |
| STATE-07 | 超过256条正文、超过8MiB的事件页、注册与提交交错、取消/删除 | 保持每条正文及原cursor，连续追页；空闲等待、取消释放，新runtime没有100/300ms读取循环；旧runtime仅明确不支持新协议时保留300ms兼容，每次重连重新协商 | local_events_watch、local_events_compat、events_watch、postgres_event_stream |
| STATE-08 | 404/401/429/503、心跳超时、恢复、隐藏/离线、延迟旧mode帧 | 退避/集中恢复；租约不续长，恢复不叠加原2/5秒轮询，隐藏助手不读取；正文200立即EOF不重置退避 | Provider + stream + http-api-chat-stream tests |
| STATE-09 | 缺CP生产表/trigger、部分source基线、人工禁用、回滚重放迁移 | 不完整来源保持legacy；operator开关优先；新基线完成前不宣布通知能力 | notification roles_test |
| STATE-10 | Thread工作面通知模式空闲、变化、临时失败、切项目、退回legacy | 空闲snapshot/events GET为0；通知Pull一次；legacy继续原游标，模式切换不清空快照 | use-project-workbench tests |
| STATE-11 | 首scope基线延迟、最后连接关闭后重新订阅、缓冲中有早期legacy快照 | initial已完成mode协商，旧缓冲不使模式回退；相同版本轮换不补拉业务 | notification follow订阅回归 |

每一项的覆盖状态以实际成功执行记录为准；本地验证完成记录随本次任务 Review 保存。新增测试或映射本身不是运行通过证据。

## 证据与未验证范围

本地证据目录为 `output/playwright/skybot-state/`，不提交截图和临时日志。浏览器报告记录请求计数、连接数、页面错误及1024/1440/1920视口几何和截图；真实PG/SQLite、race、全前端测试与生成漂移按任务 Review 的命令及退出码核验。

未验证：部署后的认证浏览器与真实开发机整体 E2E、生产连接规模与数据库负载、真实模型/IM业务，以及端到端延迟分位。不把加速时间的5分钟夹具结果解释为线上5分钟压测。
