---
type: Architecture Decision
title: 群附件任务先受理与独立材料版本
description: 以真实群请求预受理同一 Work，独立解析材料并冻结报告引用，明确缺口决策及缓存生命周期。
tags: [architecture, lark, work, material, report, lifecycle]
status: stable
updated: 2026-10-14
sources:
  - id: intake
    resource: /components/control-plane/internal/bootstrap/application/work_intakes.go
    title: 群请求先受理 Work
  - id: material-versions
    resource: /components/control-plane/internal/channel/nativereport/materials_versions.go
    title: 材料独立版本
  - id: lifecycle
    resource: /components/control-plane/internal/channel/groupmaterials/lifecycle.go
    title: 缓存到期与实际删除
---

# 群附件任务先受理与独立材料版本

## 背景

正文压缩会隐藏早期上传的附件。同步解析会使任务长期不可见，并受到消息受理超时限制。将材料变化等同于需求变化，会让同一目标的续做发生冲突；只有文件附录也不足以核查报告结论。

## 决策

可信群讨论收录与执行身份继续分离。任何群成员可提供材料，只有任务发起人绑定 Fusion、承担执行身份并作出材料缺口决策。以持久、受验真的群请求先建立同一 Work 和群公开投影，再由受监督的后台处理器固定材料；不伪造已运行的模型回合。

附件来源独立于正文压缩，选择范围受当前历史权限和讨论截止位置约束。需求、材料和报告分别演进；每份报告冻结其采用的需求和材料版本。材料重试、补充或解析恢复不自动改变调研目标。

关键材料缺口默认阻止分析，发起人可重试或明确接受部分材料交付。结论引用必须落在实际读取的固定材料位置，并使用供应商提供的原消息入口。缓存不授予永久来源访问权；新的读取复验来源，撤回及过期禁止继续使用旧缓存。平台材料缓存采用有限保留与可恢复实际删除；公开报告和个人工作区副本采用各自生命周期。

## 后果与被否方案

受理、材料处理、模型执行与群交付各自可见，恢复仍沿同一任务推进。增加了持久来源证明、材料处理与清理责任，但不引入第二种任务权威或上传者账号绑定。

否决在消息回调/受理窗口内完成所有解析、由模型文字推断任务状态、用需求版本代替材料版本，以及把固定缓存当作永续权限。精确处理参数和协议由代码及测试表达。
