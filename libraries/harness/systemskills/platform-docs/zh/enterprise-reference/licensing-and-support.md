# 版本对照、授权与支持

> 对比 Harness 社区版与企业版，了解社区版自部署路径、商业授权和支持方式。

> 官方文档：https://skymythos.ai/zh/docs/licensing-and-support/

SkyMythos Harness 提供 **Skyloom Community Edition（社区版）**和 **Skyloom Enterprise Edition（企业版，商业授权）**。本节对比版本授权与部署路径，并说明用量查看和支持方式；也可直接访问[定价页](/zh/pricing)。

## 版本对照

| 对比项 | 社区版 | 企业版（商业授权） |
| --- | --- | --- |
| **产品与授权** | Skyloom Community Edition 采用含附加商业条款的 **SkyMythos Source-Available License**，属于源码可用。 | Skyloom Enterprise Edition 为专有软件，须签署独立书面商业协议。 |
| **部署与使用** | 自行部署和管理；许可条款范围内，个人、学术、评估及组织内部使用免费。 | 为组织提供私有化部署与定制；评估、预发布和生产使用均需先签署协议。 |
| **功能范围** | 研发任务、托管智能体、定时任务、独立沙箱、知识检索、内置固定角色与个人数字员工训练。 | 在社区版基础上，增加[自定义角色与权限矩阵](zh/features/roles-permissions.md)、[群组协作](zh/im-integration/index.md)、[密钥代理](zh/features/security-sandbox.md)、[执行审计](zh/features/observability.md)、[团队成本分析](zh/features/administration.md)、[知识同步与质量评估](zh/features/knowledge-suite/knowledge-sync.md)和[员工资产训练](zh/features/employees.md)。 |
| **支持与起点** | 按随附文档和[社区版自部署步骤](#community-self-hosting)自行使用。 | 交付与支持范围按项目约定，欢迎[咨询企业项目](/zh/poc?enquiry=enterprise#main-content)。 |

具体能力以实际发行版本为准，企业版还以协议约定为准。模型和基础设施费用独立于软件授权费用。

## 社区版自部署

1. 从 [github.com/skymythos/skyloom](https://github.com/skymythos/skyloom) 获取社区版源码，阅读随附的 `LICENSE` 与 `README.md`。若页面显示 404，请先确认已登录有访问权限的 GitHub 账号，或联系 [licensing@skymythos.ai](mailto:licensing@skymythos.ai) 咨询获取方式。
2. 按 README 的 Quick Start 准备依赖，包括 `make run-local` 所需的 Kubernetes 运行环境；使用该命令在本机启动，或按 Kubernetes 部署指南在自己的基础设施上部署。
3. 配置自选模型网关和凭据后创建任务；使用真实数据前，先核对环境与对外连接。

社区版在完整许可条款范围内允许上述使用。向第三方提供托管或多租户服务、商业再分发或有偿客户交付，以及移除、遮盖或修改品牌标识与许可控制，或绕过许可控制，均需另行取得书面授权。独立第三方组件继续适用各自的许可证。

## 商业模式与两类合作路径

企业版仅提供**私有化部署与定制**，按照实际交付范围单独评估报价。团队可以先开展试点，也可直接进入项目评估：

| 合作阶段 | 适用场景与范围 | 评估与报价方式 |
| --- | --- | --- |
| **场景试点验证（POC）** | 围绕 1–2 个真实部门或研发场景，在受控环境中按约定标准开展端到端验证 | 按试点范围、接入方式与支持周期单独评估报价 |
| **企业正式部署** | 在企业自有基础设施交付，并按约定提供定制与集成 | 按使用人数、部署架构与集成范围单独报价 |

## 三项清晰的费用边界

1. **商业软件授权**：企业版的许可费用和使用范围以书面协议为准。
2. **部署与企业集成服务**：涉及私有化集群规划、企业 SSO/IM 连接及定制适配的实施支持，按实际交付范围单独核定。
3. **自有模型费用独立结算**：SkyMythos 对接企业自有大模型或自选模型网关，底层大模型推理与向量化 Token 费用由企业与模型供应商独立结算，不包含隐形加价。

## 用量查看与成本归因路径

在日常使用中，成员与管理员分别通过以下入口核对资源消耗：

- **个人与执行级视角（`可观测性 → 用量与成本`）**：成员可按模型与时间范围查看自己有权访问的 SkyBot Turn、研发 Task 与 Automation Run 的输入/输出 Token 及已登记计价模型的已知成本（[详情见可观测性](zh/features/observability.md)）。
- <Enterprise /> **团队成本分析**（`团队 → 成本分析`）允许具有相应权限的成员按成员查看模型费用分布。两版均可查看[成员用量](zh/features/administration.md)。

> **界面说明**：具有相应权限的成员可在团队设置中查看成员用量、成本分析（企业版）与模型配额
> - 1. **团队管理导航**：管理成员、用量、配额和 OpenAPI 密钥。企业版另有成本分析。
> - 2. **工作空间基本信息**：编辑工作空间名称与描述。
> - 3. **保存设置**：保存工作空间基本信息。

> **关于“未知费用”字段的说明**
> 如果在界面中某次运行的费用显示为未提供或未知，通常表示对应模型目录未配置单价元数据或遥测采集链路尚未接通，**不代表该次模型调用为零成本**。

## 联系我们与获取企业支持

- **预约 POC 试点评估**：前往[预约 POC](/zh/poc)，填写公司名称、关注场景与希望验证的目标。
- **企业项目与授权咨询**：前往[企业项目与报价咨询](/zh/poc?enquiry=enterprise#main-content)，与顾问沟通私有化部署、定制需求与商务报价。
- **技术问题协助**：反馈运行或部署异常前，请先对照[异常提示与故障排查说明](zh/faq-troubleshooting/troubleshooting.md)整理脱敏后的环境与复现清单，切勿在沟通材料中附带任何明文密钥或私有正文。
