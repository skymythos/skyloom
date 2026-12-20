---
type: Architecture Decision
title: Skybot 结构化决策采用 A2UI
description: 在既有问题与回答生命周期内采用 A2UI 呈现可编辑决策，保留执行、授权和历史记录的权威。
tags: [skybot, a2ui, assistant-ui, decisions]
status: stable
updated: 2026-11-13
sources:
  - id: a2ui-overview
    resource: https://a2ui.org/concepts/overview/
    title: A2UI 的组件目录、界面状态与交互回流
  - id: question-surface
    resource: ../../../components/console/web/src/components/assistant-ui/a2ui/question-surface.tsx
    title: Skybot 决策界面的隔离与生命周期
---

# 背景

Skybot 已有只读生成式界面和持久结构化提问。方案选择与参数补充需要可编辑界面，但不能因引入展示协议而另建问题、审批或执行权威。

# 决策

保留 assistant-ui 对话、原有消息布局及共享控件。首批在 Skybot 的结构化提问中采用官方 A2UI 核心与 React 渲染器；组件目录由宿主登记，沿用现有字段与提交验证。

领域问题是可恢复来源，客户端将它确定性转换成 A2UI 界面。输入先修改当前问题草稿，显式提交才沿原问题回答接口返回；问题身份、当前版本、权限与幂等继续由既有业务链路治理。展示端不提供业务写操作或远程函数目录。

同一问题的状态与错误更新不重建输入。切换会话保留当前访问生命周期内的未发送答案；退出或失去访问时清理，迟到回调不恢复旧草稿。刷新恢复服务端问题与已保存回答，未发送答案继续遵循浏览器内存草稿合同。

创建或渲染界面失败时回到原表单，并使用同一答案与提交处理。已回答问题沿原摘要回放。其他工作面和历史生成式内容保持各自协议。

# 后果与取舍

本次可验证 A2UI 的字段绑定、局部更新和动作回流，并复用已存在的回答续接能力。增加了第三方状态与渲染依赖，需要验证浏览器组合和卸载隔离。

没有选择直接接受任意远端 A2UI 消息：这需要另外定义目录协商、消息持久化、重放和动作授权。当前也不让模型用界面数据声明批准或绕过业务命令。真实模型效果、部署与认证业务验收独立于本地实现和夹具验证。
