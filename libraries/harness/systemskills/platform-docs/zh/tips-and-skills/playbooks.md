# 常见组合与岗位参考

> 汇总高频高价值的平台能力组合（知识召回、代码交付、文档处理、连接协同）以及企业 8 大核心岗位的开箱落地配置速查表。

> 官方文档：https://skymythos.ai/zh/docs/playbooks/

在日常企业落地中，团队往往不需要从零拼装复杂工作流。以下整理了 SkyMythos 最常复用的**四类常见能力组合**以及覆盖企业 **8 大核心职能岗位**的快速落地对照表；如需查看分步实操样例，可直接前往[实践案例一至九](zh/practice-cases/practice-doc-processing.md)。

## 四类常见能力组合

| 能力组合 | 核心构成 | 解决什么问题 | 典型参考案例 |
| --- | --- | --- | --- |
| **知识溯源问答与报告组合** | `SkyBot 项目` + `企业知识库` + `原文引用` | 让制度咨询、客户反馈归因与调研报告每一条结论都有发布版本原文可查 | [案例 1](zh/practice-cases/practice-doc-processing.md) / [案例 7](zh/practice-cases/practice-lark-knowledge.md) |
| **合规起草与专业分工组合** | `数字员工` + `权限隔离知识库` + `人工审批` | 将 HR、法务、财务标准模板固化给专业员工，严守最小权限与人工终审边界 | [案例 2](zh/practice-cases/practice-compliance-writing.md) / [案例 5](zh/practice-cases/practice-self-evolution.md) |
| **工程研发与门禁交付组合** | `云电脑 & 本机连接器` + `Tasks` + `Flows` + `Unit Gate` | 从需求与仓库基线出发，在隔离 Sandbox 或本机连接协同完成编码、单测门禁与 Git Diff 交付 | [案例 6](zh/practice-cases/practice-git-delivery.md) |
| **托管服务与自动调度组合** | `Autopilot（Managed Agents & Automations）` + `Sessions 审批` + `统一用量` | 对外通过企业 IM / OpenAPI 提供 7×24 有状态智能体服务，内部按 Cron 与事件自动出报并核对 Trace 与成本 | [案例 4](zh/practice-cases/practice-daily-briefing.md) / [案例 8](zh/practice-cases/practice-managed-agents-im.md) / [案例 9](zh/practice-cases/practice-managed-agents-openapi.md) |

> **界面说明**：在能力市场复用经过团队验证的 Skill、MCP 与 Flow 资产组合
> - 1. **资产分类**：切换 MCP、Skill、Task Flow 与 Task Node。
> - 2. **搜索、筛选与视图切换**：按关键词、范围、分类和作者筛选，切换卡片或列表。
> - 3. **新建 Skill**：进入 Skill 创建入口。
> - 4. **资产卡片**：查看名称、可见范围、作者及更新时间，安装或查看详情。

## 企业 8 大核心岗位落地速查矩阵

对齐官网[岗位解决方案](/zh/solutions)，不同部门推荐按以下配置起步：

| 核心岗位 | 典型高频场景 | 推荐入口组合 | 必备前置能力与资料 | 关键人工把关节点 |
| --- | --- | --- | --- | --- |
| **HR 人力资源** | 制度问答、岗位 JD 起草、候选人评估纪要整理 | SkyBot 项目 + 知识库 + 数字员工 | 发布《员工手册》《招聘评分标准》至受权知识库 | 录用决策、薪酬沟通与对外 Offer 发送 |
| **财务（Finance）** | 报销合规初审、制度条款对照、月度差异说明起草 | 数字员工 + 知识库 + Autopilot | 发布《差旅与报销制度》；接入只读账单脱敏表 | 付款审批、正式财务报表签发与入账动作 |
| **法务（Legal）** | 合同条款比对清单、合规基线核对、风险批注摘要 | SkyBot 项目 + 知识库（严格权限隔离） | 建立独立权限隔离的法务知识库与标准合同范本 | 法律意见定稿、对外签署与风险豁免拍板 |
| **销售（Sales）** | 客户需求梳理、方案材料检索组装、跟进纪要汇总 | SkyBot + 企业知识库 + 飞书/Lark 连接器 | 同步最新脱敏产品白皮书、FAQ 与授权案例库 | 商业报价承诺、合同折扣与正式客户外发 |
| **市场与运营** | 反馈归因、活动复盘报告、周度内容排期辅助 | SkyBot 项目 + 数字员工 + Autopilot | 品牌规范文档、历史活动脱敏数据与渠道文案手册 | 公开渠道发布、投放预算调整与对外公告 |
| **产品（Product）** | 竞品与用户访谈整理、PRD 结构化草案、验收清单 | SkyBot 项目 + 知识库 + Tasks（看文档） | 产品历史决策记录、架构说明与设计系统规范 | 需求优先级排序、上线范围拍板与变更发布 |
| **软件研发** | 需求研发交付、单测补全、Code Review 初筛、排障 | 云电脑/本机连接器 + Tasks + Flows/WorkNodes | 个人 Git 凭据、代码规范 Skill、测试门禁命令 | 架构变更审批、Git 代码合并与生产发布 |
| **IT 与管理** | 接入数据流评估、工单初诊、成员用量、团队成本分析 <Enterprise /> | 可观测性 + 团队/平台管理 + 连接器 | 网关目录、沙箱集群配置、企业 SSO（IdentityLink） | 成员权限开通/吊销、生产变更与模型出口批准 |

> **准备开始企业试点？**
> 如果你正在组织跨部门试点或技术评估，请继续阅读[企业接入准备与 POC 验收](zh/enterprise-reference/private-deployment.md)，或查看[版本对照、授权与支持](zh/enterprise-reference/licensing-and-support.md)。
