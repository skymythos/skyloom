---
type: Test Case
title: 知识库导入进度与正文权限隔离
description: 覆盖普通成员全库统计、只读正文、外部消费隔离、版本生效与刷新失败的组合行为。
tags: [knowledge, indexing, workspace, permissions, progress, regression]
status: stable
updated: 2026-11-08
sources:
  - resource: ../../../components/control-plane/internal/knowledge/index_progress_test.go
    title: 服务权限与索引证据回归
  - resource: ../../../components/control-plane/internal/transport/httpapi/knowledge/index_progress_test.go
    title: HTTP 聚合合同与拒绝路径
  - resource: ../../../components/console/web/src/pages/knowledge-base-page.test.tsx
    title: 普通成员概览与刷新组合回归
---

# 知识库导入进度与正文权限隔离

目标见[产品规格](/business/knowledge-index-progress.md)。前提是成员已获准读取目标库；正文读取、编辑与发布权限沿用既有策略。

| 用例 | 操作 | 预期 |
| --- | --- | --- |
| 同工作区只读成员 | 库含已就绪、排队、处理、失败、未知及未发布文档，以具有只读授权的工作区成员（Viewer）读取详情 | 返回完整聚合；canManage 仍为 false，不能读取草稿正文或执行写入 |
| 已具共享编辑权的 Member | 读取同工作区库的进度与草稿 | 既有共享编辑权不变，返回独立进度；读取进度不额外授予删除权 |
| 外工作区共享读者 | 通过 Grant 或组织公开读取库，另覆盖个人库共享 | 不返回额外聚合，不暴露草稿标题、正文或数量；仅显示已授权文档 |
| 无访问权限 | 调用详情及正文列表 | 拒绝，不访问数据面或泄漏统计 |
| 就绪推进 | 数据面将待发布版本变为 ready，普通成员仅轮询详情，随后列目录和检索 | 当前发布指针提升，新版本可见并可召回；同次请求复用单版本观察 |
| 证据失败 | 上游不可达、缺 checkedAt、错误版本或未知状态 | 计入 unknown，不伪装 ready，不编造核对时间 |
| 空库与附件 | 读取无文档库及仅含附件的库 | 数量准确，不编造数据面核验时间 |
| 页面独立统计 | 详情返回 231/1/229/1，而正文列表只有已生效 1 篇 | 概览显示总数 231、可检索 1、索引处理中 230；无草稿正文或写入口 |
| 列表局部故障 | 正文列表加载中或读取失败 | 全库统计仍显示，最近更新单独表示加载或错误 |
| 进度刷新 | 先返回排队状态，再返回全部就绪或依赖失败 | 处理中轮询；完成后停止并刷新正文目录；失败保留上次统计并提示 |
| 普通消费者回退 | 详情不含全库聚合 | 仅统计已授权文档，不推断未获授权的队列 |

自动化映射为上述来源文件；新增页面的 231 与 1 差异回归须能在修复前失败。覆盖存在不等于当前执行通过；本次运行及真实桌面 production 证据记录在任务 Review，部署普通账号业务 E2E 单独说明。
