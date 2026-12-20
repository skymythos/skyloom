---
type: Test Case
title: 平台管理、工作区设置与连接器端到端测试用例
description: 覆盖个人资料保存归位、工作区成员分配引导、全局搜索与模型访问权限、Gateway 容量预设、管理员工作区直达、飞书回调前置及控制面滚动升级的认证业务验收。
tags: [e2e, settings, account, members, llm-gateway, feishu, connectors, helm]
status: stable
updated: 2026-12-01
verified:
  - by: agent:antigravity
    at: 2026-12-01T19:06:00+08:00
sources:
  - resource: /quality/test-cases/e2e-suite/execution-guide.md
    title: 平台全模块 E2E 执行编排与通用验收基线
---

# 平台管理、工作区设置与连接器端到端测试用例

关联基线：[执行编排与通用验收基线](/quality/test-cases/e2e-suite/execution-guide.md)。

## 前置条件

已登录具备平台管理员权限的账号（如 `harness-admin`），桌面视口 `1440×900`；`minikube-ubuntu` 已使用最新 Helm Chart 完成升级部署。

## 用例清单

| Case ID | 输入与步骤 | 预期结果 | 覆盖状态 |
| --- | --- | --- | --- |
| E2E-SET-01 | 打开 `/account/profile`，修改展示名并观察 `保存 / 放弃更改` 按钮位置，再检查下方修改密码区域标题 | `保存 / 放弃更改` 按钮位于「基本资料」区块内部（实测 `y=374..406` 在卡片 `y=201..406` 内）且触发实际保存/取消恢复；密码修改区域无重复子标题 | verified（2026-12-01 minikube-ubuntu Revision 72 实测） |
| E2E-SET-02 | 进入工作区成员设置页（`/workspace-settings?section=members`）检查无可用候选成员时的下拉框与引导入口，并核对平台成员创建弹窗 | 无候选成员时下拉框禁用（`暂无可添加的平台账号`）并提供前往全局成员页入口（`/settings?section=platform-members`）；`创建账号` 弹窗正常展示引导说明 | verified（2026-12-01 minikube-ubuntu Revision 72 实测；未新增垃圾测试用户） |
| E2E-SET-03 | 在设置侧栏检索框输入 `LLM`、`Gateway`；再进入工作区模型设置页（`/workspace-settings?section=models`）查看列标题与跳转入口 | 侧栏检索匹配 `MaaS Gateway`（注：`Cmd+K` 全局快捷键当前绑定为打开全局助手抽屉）；工作区模型页列标题显示「模型访问权限」并提供前往网关配置快捷跳转 | verified（2026-12-01 minikube-ubuntu Revision 72 实测） |
| E2E-SET-04 | 在平台 LLM Gateway 管理页打开模型编辑弹窗，检查未填写上下文/输出上限的模型徽标并点击预设按钮 | 新增未填容量的模型行显示 `· 待填容量` 提示；点击 `64K / 8K`、`128K / 16K`、`200K / 32K` 分别准确回填 `65536/8192`、`128000/16384`、`200000/32768` | verified（2026-12-01 minikube-ubuntu Revision 72 实测） |
| E2E-SET-05 | 在平台管理工作区列表（`/settings?section=platform-workspaces`）检查当前管理员工作区操作按钮 | 已加入工作区 `Public` 展示「进入工作区」并可直达（当前环境无未加入工作区，管理员「加入并进入」未触发实测） | verified（2026-12-01 已加入分支实测；未加入分支由单测覆盖） |
| E2E-SET-06 | 在工作区企业身份连接器（`/w/{ws}/settings/enterprise-im/lark`）查看飞书/Lark 启用前 OAuth Redirect URL 展示与文案，并在集群核对控制面策略 | 开启企业登录即在保存 App ID / Secret 前前置展示可复制的 `OAuth 回调地址`，且已清理为 `使用企业身份登录 SkyMythos。`；`fusion-control-plane` 为 `RollingUpdate (maxSurge=1, maxUnavailable=0)` | verified（2026-12-01 minikube-ubuntu Revision 72/73 实测） |

## 自动化映射

- 个人资料保存归位与去重标题：`components/console/web/src/pages/account-profile-page.tsx`、`components/console/web/src/components/account-password-section.tsx`、`components/console/web/src/pages/settings-page.test.tsx`。
- 成员引导、工作区进入、网关搜索与容量预设：`components/console/web/src/pages/workspace-members-settings-page.tsx`、`workspace-model-settings.tsx`、`llm-gateway-settings-page.tsx`、`platform-settings-pages.tsx`、`components/console/web/src/components/product-shell.tsx`。
- 飞书 OAuth 回调前置与控制面零停机滚动升级：`deploy/helm/fusion-harness/templates/core.yaml`、`templates/ingress.yaml`、`deploy/helm/test-chart.py`。
