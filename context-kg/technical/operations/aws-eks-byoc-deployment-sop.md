---
type: Operations Runbook
title: Fusion Harness 部署实施与验收白皮书
description: 为客户自有 EKS 提供从范围冻结、首次安装和业务签收到升级、回滚与恢复的逐步操作手册。
tags: [deployment, aws, eks, byoc, helm, recovery]
status: draft
updated: 2026-11-23
---

# Fusion Harness 部署实施与验收白皮书

**AWS EKS BYOC 客户交付版** · 文档版本 1.0 · 2026-11-23

本手册供客户平台管理员、数据库与安全负责人、业务验收人和 Fusion 交付工程师共同执行。参考站点在客户 AWS 账户中使用 EKS EC2 节点、EBS CSI `gp3`、gVisor、客户 S3 与 HTTPS Ingress，按一个 Helm release、一个独立 namespace 和一个企业 Organization 交付。示例使用内置 PostgreSQL 和客户模型网关，关闭内置 MaaS。外部 PostgreSQL、内置 MaaS、Automation、IM 和 VLM 随项目另行冻结配置及验收范围。

文档步骤已对照仓库实现。客户 EKS 的安装、业务执行与恢复结论由现场证据填写。Marketplace 采购和合同授权沿用商务交付流程。不同平台使用 [ACK 部署说明](../../../deploy/helm/README.md#4-阿里云-ack--aws-eks-与其他云) 或 [Minikube 部署 SOP](local-minikube-service-deployment-sop.md)。

## 1. 项目启动与范围冻结

本章形成可执行的变更单。验收负责人确认范围和判定标准后，平台管理员才开始准备客户资源。

| 角色 | 主责 | 交接物 |
| --- | --- | --- |
| 客户变更负责人 | 确定窗口、上线或回退、关闭变更 | 批准的变更单、最终结论及签收 |
| 客户平台与安全管理员 | EKS、节点、IAM、网络、存储、DNS/TLS、凭据托管 | 站点基线、依赖检查结果、受控入口 |
| 客户 DBA / 数据负责人 | PG、对象、卷和密钥恢复点，恢复验证 | 恢复点清单、RPO/RTO 实测、恢复签核 |
| Fusion 交付工程师 | 发布包、兼容性、Helm 部署、故障定位 | 版本矩阵、安装与升级记录、复测证据 |
| 客户业务验收人 | 用户、Workspace、验收样本、业务结果 | 已确认的用例、证据及业务签收 |

### 1.1 冻结交付边界与维护窗口

**关注与责任**　客户变更负责人明确目标环境、受影响用户及变更授权。首次安装、已有 Helm 升级、旧安装迁移分别走各自路径。

**准备**　环境与账户清单、当前安装类型、业务开通范围、访问边界、受影响工作负载、发布与值班联系人。

**执行**　登记账号、区域、集群、namespace、release、Organization、域名和是否已有用户数据。确认功能选项、预计并发与容量需求，约定维护窗口、验收最晚时间、停写范围、回退决策人，以及可容忍的数据丢失量（RPO）和服务恢复时间（RTO）。旧 Docker/shell、同名资源归属不明或存储迁移，先按 [命名与升级规则](../adr/fusion-naming-and-upgrade.md)执行独立迁移。

**验证与留证**　变更单与客户环境台账一致。每个选配项有明确的开通或不适用结论，每项必过验收有责任人、样本和预期结果。记录变更单编号和确认时间。

**未通过时**　保留待确认项及责任人，涉及目标、权限或数据风险的未知项关闭后再进入操作窗口。

### 1.2 冻结版本与验收样本

**关注与责任**　Fusion 交付工程师锁定要部署的版本，客户业务验收人确认能产生明确预期的样本。

**准备**　Release 和发布说明、目标节点架构、Registry 清单、测试账号与 Workspace、测试文档、Skill、测试 Git 仓库（启用 Git 时）。

**执行**　登记 tag、commit、Chart version/appVersion 和镜像摘要。覆盖静态工作负载、initContainer、Hook，以及 Task、开发机与 Skill 物化的动态镜像；将无业务数据的验收样本与版本一并冻结。当前仓库 Release 指定 `linux/amd64`，其他架构须按实际发布物重新验收。

**验证与留证**　使用 `SHA256SUMS` 校验附件，核对 `provenance.json`、Chart 元数据及目标仓库回读摘要。记录接受的测试账号角色、预期输出及验收时限。镜像同步后按目标仓库实际 digest 更新部署清单。 [Release 合同](../../../deploy/helm/README.md#release-发布包)

**未通过时**　停止使用来源、架构或摘要不明的包；由发布方补齐。验收样本或成功标准有分歧时，双方确认后进入环境预检。

**放行条件**　已批准变更单、版本清单和用例清单进入同一交付记录，现场执行人可访问其最新版本。

## 2. 站点准备与依赖预检

本章由客户平台管理员主导。每个依赖按实际安装身份、节点和网络路径验证，结果进入预检记录。

### 2.1 核对 AWS 身份、集群与命名空间

**关注与责任**　平台管理员控制变更作用域，集群级依赖由客户授权的集群管理员管理。

**准备**　AWS 安装身份、目标 EKS API 的网络访问、独立 kubeconfig、Helm 3、kubectl、Bash、jq、Python 3、curl 和 SHA-256 工具。Kubernetes 版本与目标发布要求匹配。

**执行**　用 STS 检查账号，显式指定区域、EKS 集群和 context，核对 API 地址、节点架构、namespace 与 release 归属。基于渲染清单复核安装角色对所需资源、Helm 记录和 Hook 的权限。首次安装使用独立 namespace，升级复用原作用域。命令见附录 A.1。

**验证与留证**　账号与集群 ARN、API 端点和目标 namespace 与变更单一致。角色能检查和管理目标资源，旧 release 的名称、状态与 revision 可追溯。记录集群与角色标识，凭据值留在客户密钥系统。 [AWS kubeconfig 说明](https://docs.aws.amazon.com/eks/latest/userguide/create-kubeconfig.html)

**未通过时**　由客户管理员修正部署身份、RBAC 或连接路径。遇到已有同名资源，先确认归属和迁移方式。

### 2.2 验证镜像、节点隔离与卷

**关注与责任**　平台管理员确认真正的调度、拉取、运行和卷读写能力，覆盖普通节点和 Sandbox 节点。

**准备**　镜像清单及节点拉取权限、EBS CSI、预建 `gp3`、Agent Sandbox CRD/Controller、已装配 `runsc` 的节点组、与 CRI handler 一致的 `RuntimeClass/gvisor`、实际执行 NetworkPolicy 的 CNI。

**执行**　在相关节点组拉取已冻结的镜像并核对架构。用实际消费 Pod 申请、挂载、写入、重新挂载并读取一个临时 EBS PVC。在独立测试 namespace 创建真实 Sandbox，核对 Controller、节点、RuntimeClass 和 Pod Ready，由节点管理员检查该容器对应的 `runsc` shim。仓库本地安装脚本会同时安装 NetworkPolicy 执行器。已有执行器的生产集群使用经客户审查的清单单独安装 Controller。

**验证与留证**　镜像全部可拉；PVC Bound 且重挂载前后校验值一致；真实 Sandbox Ready，Pod 位于预期节点，运行时证据指向 `runsc`。记录 PV/PVC、节点与 AZ、测试 Pod、镜像 digest 和 Controller 版本。标准 EKS `gp3` 使用 `ebs.csi.aws.com` 与 `WaitForFirstConsumer`。EKS Auto Mode 使用独立 provisioner，须另行验证运行时和持久卷路径。 [AWS EBS CSI](https://docs.aws.amazon.com/eks/latest/userguide/ebs-csi.html) · [Auto Mode StorageClass](https://docs.aws.amazon.com/eks/latest/userguide/create-storage-class.html) · [Agent Sandbox 前置](../../../deploy/prerequisites/agent-sandbox/README.md)

**未通过时**　分别检查节点 IAM/Registry、连接 CSI、调度与 AZ、CRI handler 或 Controller 事件。修正一项后保留原失败现象并重跑对应探针。

### 2.3 验证入口、依赖网络与隔离路径

**关注与责任**　平台和安全管理员控制管理员入口、业务入口及数据出站，避免各段链路只从运维终端验过。

**准备**　域名、DNS 解析、Ingress class、证书及签发方式、允许的源与目的清单、控制面和 Sandbox 的实际网络路径。启用外部事件时准备独立回调入口。

**执行**　对既有入口，从客户用户网络验证目标域名和证书。由 Ingress Controller 创建新负载均衡器的站点，先验证域名和证书准备情况，将实际 TLS 与目标健康检查列入 3.2 和 4.2。确认业务 Ingress 指向 `fusion-http:8080`，外部事件入口指向 `fusion-control-plane:8081`。分别从控制面与 Sandbox 所在网络测试各自所需的模型、Git、S3 与 PostgreSQL 路径。使用受控探针验证允许路径和拒绝路径，最终应用路由和 NetworkPolicy 在 4.2、5.2 复验。

**验证与留证**　既有入口的 DNS 与预定负载均衡匹配，TLS 名称、信任链和有效期通过。新建入口的域名、证书签发方式、切换责任人与验收点已登记。批准的网络路径可达，禁止路径被拒绝。记录源工作负载、目的、测试时间与实际 HTTP/TCP 结果。

**未通过时**　按 DNS、负载均衡、证书、路由、NetworkPolicy 和对端拒绝逐层定位。保留管理访问范围，避免扩大网络权限以继续安装。 [云入口与 TLS](../../../deploy/helm/README.md#4-阿里云-ack--aws-eks-与其他云)

### 2.4 验证 PostgreSQL、S3 与 Secret

**关注与责任**　DBA 和平台管理员明确数据落点、权限、凭据归属和可恢复性。控制面在基础阶段就需要能力资产和 Knowledge 两个对象存储配置。

**准备**　内置 PG 的存储配置或外部 PG 的连接、角色、扩展与证书；两个 S3 bucket、访问策略和专用凭据；平台密钥、Mem0、LightRAG 和可选组件的 Secret。备份存储由数据负责人确认。

**执行**　配置并实际测试两个 bucket 的读写与校验。外部 PG 由 DBA 以实际角色验证连接、权限、pgvector、LightRAG schema、search_path 和目录同步权限。按附录 A.2 准备同 namespace 的 Secret；已有站点复用原平台加密密钥、数据库接入与存量卷。外部 S3 路径使用当前应用支持的静态凭据。

**验证与留证**　两条对象存储路径均完成写入与读取校验，外部 PG 使用实际账户连通并通过所需权限检查。记录脱敏的 Secret 引用、凭据版本、bucket 与测试对象校验值，确认备份及恢复人可取得原密钥。 [对象存储合同](../../../deploy/helm/README.md#5-对象存储和-knowledge) · [LightRAG 数据库合同](../../../deploy/helm/components/README.md#lightrag)

**未通过时**　用实际调用身份区分认证、授权、端点格式与网络问题。若密钥归属或备份不可证，延后写入持久状态。

**放行条件**　身份、镜像运行、存储、网络和凭据预检均由客户确认；需待应用启动才能验证的项目已登记到第 4、5 章。

## 3. 发布配置与基础平台安装

本章把已复核的现场配置转换成首个 Helm revision。首次安装保持管理员可访问的受控入口。已有 release 升级完成第 1、2 章复核后，进入第 7 章。

### 3.1 复核站点配置并渲染

**关注与责任**　Fusion 交付工程师与平台管理员确认 Helm 最终使用的参数、镜像与 Secret 引用。

**准备**　同 tag 的 Chart、环境预设和源码工具；镜像清单、`site.yaml`、`helm-private.yaml`；已存在的目标 namespace 与前置 Secret。

**执行**　按附录 A.2、A.3 配置 AWS preset、镜像、站点与私密覆盖。基础阶段显式关闭 `lightrag.required` 和 `lightrag.enabled`，仅供首次初始化 Organization。用打包后的 Chart 执行 lint 和 template，在受限目录复核输出。

**验证与留证**　lint 通过。控制面、Gateway、存储、Ingress、Job 与预期一致，镜像和 Secret 引用位于目标环境，LightRAG 此时未渲染。记录文件摘要、镜像引用和已审核的配置差异，留存脱敏清单。

**未通过时**　更正模板和值优先级，复审通过后才提交集群变更。

### 3.2 安装基础平台并检查启动

**关注与责任**　平台管理员在已确认 context 执行 Helm。Fusion 工程师检查工作负载实际状态和初始目录同步。

**准备**　通过的基础渲染结果、约定的 Helm 等待时间、受限 HTTPS 入口和管理员接入方式。

**执行**　按附录 A.3 安装基础平台并等待工作负载和 Hook。查看 Helm 状态、Pod、PVC、Job 与事件，检查 HTTPS 上的 `/healthz`、`/readyz`。

**验证与留证**　Helm release 成功，所需 Pod Ready、PVC Bound，`fusion-runtime-catalog-sync` 完成，两条健康端点成功；客户管理员可以打开初始化页。记录基础 revision、实际镜像和 Job 状态。

**未通过时**　按附录 B.1 定位失败。修复后复用同一 release、namespace、密钥和数据，既有稳定 revision 时按 7.3 决策。

### 3.3 初始化 Organization 和首位管理员

**关注与责任**　客户平台管理员建立唯一企业 Organization，并接管管理员身份和后续访问。

**准备**　受控 HTTPS 入口、`secrets.setupToken` 的受限读取权限、首位管理员身份、组织信息和管理平台地址。

**执行**　完成初始化、退出后重新登录。通过页面或已认证的 `GET /api/v1/auth/me` 读取 `data.organizations` 中的实际 ID，填入 `components.yaml`。配置实际管理平台公网地址。启用 Webhook 时登记独立地址和外部已注册的回调。

**验证与留证**　客户管理员能重新登录，组织名称与 ID 一致；后续 Helm 配置使用真实 Organization ID。若启用回调，回调域名、路径和外部注册值一致。记录组织 ID 与管理员确认时间。

**未通过时**　检查登录、Cookie、外部地址与初始化记录。遇到已初始化环境，确认原组织归属并恢复管理访问。

**放行条件**　基础平台状态正常、原始 revision 可查，客户管理员已登录目标 Organization。此时可进入组件安装，业务入口保持受控。

## 4. 完整组件安装与基础验收

本章启用完整交付所需的 LightRAG，配置平台模型并证明它们从真实站点可用。

### 4.1 配置模型、启用 LightRAG

**关注与责任**　Fusion 工程师和客户模型管理员确认 LightRAG 的组织绑定、LLM 路由与 Embedding 合同。

**准备**　真实 Organization ID、受审查的 LightRAG 镜像、组件 Secret、平台默认 LLM 的 Base URL/Model ID、平台 Embedding 配置与外部 Embedding 的模型、维度、凭据。使用内置 Embedding 时采用相应组件指引。

**执行**　配置支持 Chat Completions 的平台默认模型，登记平台 Embedding 并做认证调用。填入组件 values，启用 `lightrag.required=true` 与 `lightrag.enabled=true`，在同一 Chart 版本和同一 release 上做完整渲染及 Helm upgrade。站点按已冻结范围启用其他组件。 [组件配置](../../../deploy/helm/components/README.md) · [MaaS 模式](../../../deploy/helm/maas.md)

**验证与留证**　经真实调用取得 LLM 回复和 request ID；Embedding 输出非空，全部是有限数值，长度等于配置维度，模型 ID 与实际调用合同一致。确认 LightRAG 就绪，已绑定真实 Organization 和正确数据面，记录完整 revision、模型 ID、维度和脱敏请求 ID。

**未通过时**　区分平台模型和 LightRAG 专用 Embedding 调用、组织 Runtime 绑定、凭据和 PG schema。已持久化的 LightRAG 绑定及 API Key 轮换按组件手册处理。

### 4.2 检查运行镜像、存储、入口和观测

**关注与责任**　平台管理员与 Fusion 工程师确认实际集群状态能回溯到发布和环境记录。

**准备**　完整发布清单、Chart revision、管理员权限、约定的遥测查询入口和一条带执行时间的验证请求。

**执行**　运行附录 A.4。比对实际镜像 ID、初始化 Job、目录同步、持久卷、HTTPS 探针及 Skill 参数。若镜像引用为多架构 index，核对节点实际平台对应的子摘要。确认管理员目录中的新 Task 与开发机镜像。将一条真实应用请求关联到站点遥测。

**验证与留证**　Helm 到 Pod、镜像、目录引用有完整关联；所需 PVC Bound，健康与入口通过；观测记录可按时间和请求或执行标识查到。记录实际对象状态、证书验证、摘要及查询证据。

**未通过时**　先区分声明、已运行版本与外部服务状态。修复并复验相关入口，保留 Hook 日志和异常现场。

**放行条件**　整套组件、模型调用、卷和遥测的基础证据齐全。业务验证仍需由目标角色执行第 5 章。

## 5. 业务用例验收

客户验收者应在约定的客户环境和真实登录态下使用冻结样本。表单记录实际结果、证据与复验时间；启用的选配项按同一口径执行。

### 5.1 登录、Workspace 与权限

**关注与责任**　客户平台管理员与业务验收人验证角色和作用域，覆盖一条允许路径和一条拒绝路径。

**准备**　授权验收成员、未授权账号、目标 Organization、Workspace、预期角色及一项可判定的工作区操作。企业 SSO 已开通时准备双方回调与测试身份。

**执行**　用两种身份实际登录。授权成员进入目标 Workspace 并完成约定操作；未授权账号尝试同一资源或操作。

**验证与留证**　授权成员成功，未授权身份收到可解释的拒绝或资源不可见。记录角色、Workspace ID、操作及拒绝结果，截图脱敏。

**未通过时**　检查登录成功后的组织、角色绑定和企业身份映射，修复后同一对账号复测。

### 5.2 真实 Agent Task、Skill 与隔离

**关注与责任**　业务验收人确认任务完成，平台与安全管理员确认真实 Sandbox 执行和网络隔离。

**准备**　已发布的验收 Skill、目标 Workspace、实际模型权限、可重复的任务输入与预期输出；用 Git 的场景准备最小测试仓库与指定分支。

**执行**　创建含验收 Skill 的真实 Agent Task，检查实际执行和结果。记录生成的 Sandbox、运行镜像、节点与物化 initContainer。由安全管理员在隔离验收环境验证允许经 Gateway 访问 Runner，并验证未授权访问被拒绝。涉及 Git 的样本再做实际读取或约定的交付动作。

**验证与留证**　Task 到终态且结果符合预期；Skill 物化成功并有业务使用证据，节点与镜像符合版本要求；允许和拒绝探测均符合预期。保留 Task ID、Sandbox 标识、输出和两项网络检查结果。 [Skill 部署门禁](../../../deploy/helm/README.md#skill-能力部署门禁)

**未通过时**　按配置冻结、物化、调度、网络、模型或业务输入分层定位，修复后通过产品入口使用同一验收样本重跑。

### 5.3 开发机工作区持久化

**关注与责任**　客户业务验收人与平台管理员确认个人开发机的用户文件跨受支持的启停流程保留。

**准备**　验收用户、个人开发机、控制台终端访问与一份无敏感数据的测试文件。

**执行**　在约定的持久化工作区路径写入文件并计算 SHA-256。使用产品支持的停止、重新启动流程后回到原开发机，重复读取与计算。

**验证与留证**　启停前后文件内容及 SHA-256 一致，开发机仍关联原数据卷。保存开发机标识、PVC UID、两次校验值和时间。

**未通过时**　核对写入位置、卷绑定与挂载，保留原卷用于诊断，确认恢复后再复测。

### 5.4 知识库索引、召回与权限撤销

**关注与责任**　业务验收人确认文档经过真实对象存储、索引与权限链路。

**准备**　带唯一验收短语的 Markdown/TXT、文档预期内容、有权限与无权限的账号、可撤销的显式 Grant。

**执行**　创建知识库，上传文档并等待索引完成。用授权账号在 Fusion 发起召回并检查来源。对照未获授权账号的结果，再撤销显式 Grant，以原受权账号执行下一次召回。启用 VLM 时增加符合约定格式的图片样本。

**验证与留证**　授权召回命中目标文档及实际版本，知识引用可追溯；无权限尝试与撤权后请求按合同拒绝该知识访问。记录知识库 ID、文档版本、Recall Evidence 和撤权结果。 [Knowledge 分层验收](embedding-runtime-delivery.md#分层验收)

**未通过时**　按对象写入、索引状态、Embedding 和权限顺序定位。保持相同样本和角色复验，直到出现预期证据。

### 5.5 已启用功能的专项验收

**关注与责任**　每个已开通组件由该功能负责人演示实际入口和可观察结果。

**准备**　启用清单、第三方管理员、合法测试凭据、样本和预期结果。按项目预先明确 Automation、IM、MaaS 与 VLM 的用例。

**执行**　Automation 执行一次实际 Run 并检查产物；IM 用真实租户的验收用户发送消息并核对回复；MaaS 经站点实际身份完成模型调用并核对记录；VLM 从 Fusion 上传支持的样本并检查处理与召回。

**验证与留证**　每个已开通功能至少有实际请求、结果和标识。记录 Run ID、消息回执、模型请求或知识文档版本，将未开通项目登记为不适用并注明理由。

**未通过时**　判断故障在平台配置还是第三方账户、权限或网络。报告阻塞与复验条件，已开通且必过的功能保留在上线门槛内。

**放行条件**　必过用例均有客户现场通过记录。失败、阻塞和未执行分别登记，现场结果支持第 6 章的上线决策。

## 6. 上线、签收与运维交接

本章由客户变更负责人签发生产入口放行。已通过的验收结果、数据恢复材料和在岗人员应有可检索的交付记录。

### 6.1 审核证据并决定是否开放

**关注与责任**　客户变更负责人确认实际版本、平台状态、业务结果与维护风险，数据负责人确认恢复材料。

**准备**　前五章记录、恢复检查结果、开放时间、失败回退条件和运维联系方式。生产放行前按 7.1、7.4 建立数据基线并完成约定的恢复演练。

**执行**　使用附录 B.2 按章审核，业务验收人、平台管理员和数据负责人签字确认。每项选择通过、失败、阻塞、未执行或不适用，说明证据和遗留项。

**验证与留证**　必过项均有通过证据，已开通功能都有对应验证，其他遗留项有范围和责任人。签收记录包含变更单、实际版本、证据索引、上线决策、开放时间及回退决策人。

**未通过时**　保留管理入口与现有服务边界。达到维护截止时间或回退触发条件时，由变更负责人执行第 7 章的对应路径。

### 6.2 放行、观察与移交

**关注与责任**　平台管理员控制正式访问的开放节奏。接班运维人员应能根据交付记录定位应用、依赖和故障。

**准备**　批准的访问策略、生产入口和观察窗口、监控与告警负责人、用户通知与支持渠道。

**执行**　按变更单开放业务访问。从目标用户网络复测登录、Task 和 Knowledge，观察错误、请求延迟、业务任务与依赖状态。向值班人员移交站点基线、备份位置、告警及排障路径。

**验证与留证**　正式入口和已授权账号可用。观察窗口内没有触发约定回退门槛，值班人员能获取依赖与应用证据，客户验收人确认业务开启。留存开放时刻、观测快照和签收。

**未通过时**　收紧入口或暂停新任务，按影响和数据状态判断应用回滚或恢复，并更新变更单。

**放行条件**　值班接管、客户签收和变更结论均已归档，生产入口经过开放后复验。

## 7. 升级、回滚与数据恢复

本章供变更负责人、平台管理员和 DBA 执行。升级前确认何时可以回退应用，以及何时必须恢复数据后再切换。

### 7.1 固定恢复点并演练可恢复性

**关注与责任**　DBA 和数据负责人保护同一业务时间点的数据、配置和密钥，回退责任人与决策窗口需明确。

**准备**　当前稳定 Helm revision、镜像和运行时目录、加密密钥引用、数据库备份或 PITR、两个 bucket 的对象版本/清单、持久卷快照、需保留的观测数据，以及隔离验证环境。

**执行**　排空或暂停需要冻结的写入，建立对应时间点的恢复清单。PG 备份覆盖平台业务及所用的 LightRAG/记忆等 schema；S3 保留能力和 Knowledge 对象；卷覆盖约定的数据与开发机工作区。在隔离环境至少完成一次实际恢复并抽查业务。

**验证与留证**　从恢复点可恢复原密钥、可读数据库对象和 S3 内容；核对对象 SHA-256、卷文件和登录态召回。记录恢复点版本、RPO/RTO 实测和不可逆迁移边界。 [Knowledge 备份恢复](embedding-runtime-delivery.md#备份与恢复) · [Agent Memory 运行手册](agent-memory-runtime.md)

**未通过时**　暂停变更，补齐备份、访问或隔离恢复能力。确认受保护的数据范围后重新演练。

### 7.2 执行有数据的版本升级

**关注与责任**　平台管理员与 Fusion 交付工程师检查变更对现有数据库、PVC、凭据和 Runtime Catalog 的影响。

**准备**　已核对的新发布包、旧版恢复材料、迁移说明、明确的停写与回退条件、升级前的比对基线。

**执行**　按附录 A.5 更新发布输入，复用同一 release 和私密配置；执行离线渲染及联网 dry-run，检查卷、配置差异和查找现场对象所得的结果。执行 Helm upgrade，保留运行时目录同步 Hook。旧目录基线无法确认时先核对历史真实摘要，按发布手册修正。 [运行时目录同步](../../../deploy/helm/README.md#4-阿里云-ack--aws-eks-与其他云)

**验证与留证**　新 revision、Hook、镜像和受管目录一致。重跑第 4、5 章并抽查旧文件哈希、旧知识的召回证据和已有开发机的升级计划。记录新旧 revision、迁移结果与差异；已有开发机通过产品升级流程更新。

**未通过时**　停止新写入并记录已执行的迁移。由变更负责人根据兼容性、观测和剩余窗口选择 7.3 或 7.4。

### 7.3 回滚应用与受管目录

**关注与责任**　变更负责人确认旧版应用兼容当前 schema、索引、凭据和卷。Helm revision 回滚作用于发布资源。

**准备**　最近通过验收的完整 revision、旧镜像、旧版兼容性确认、适用的目录同步方式，以及待核验的受影响业务。

**执行**　暂停受影响访问，按附录 A.5 回滚到明确的 revision。检查回滚 Hook；如果目标旧 Chart 没有目录同步 Hook，通过管理员目录 API 按 `expectedRevision` 恢复应由发布管理的镜像引用。

**验证与留证**　回滚后的实际镜像、目录、证书入口与数据访问达到基线，关键业务按第 4、5 章复验。记录回滚产生的新 revision、恢复时长和保留的数据差异。

**未通过时**　保持停写与证据。旧版兼容性无法满足或出现数据损坏时，按 7.4 执行恢复。

### 7.4 在隔离环境恢复数据并切换

**关注与责任**　DBA / 数据负责人将配对的 PostgreSQL、S3、PVC 和原密钥恢复到同一个受控恢复点，客户变更负责人决定切换。

**准备**　停写后的现场快照、待恢复的受控备份、隔离 PG/bucket/卷、兼容版本和访问凭据。记录数据差异、待处理请求及明确的目标 RPO/RTO。

**执行**　恢复实际数据库扩展、角色与数据，再按清单恢复对象和卷；复用原加密密钥及兼容的应用配置。用隔离环境验证数据与业务后，按批准的切换清单更新连接和入口。核对停写期间的任务状态后处理待恢复请求。

**验证与留证**　数据库可读、密文可用、对象校验通过、历史工作区文件与知识证据可查。完成登录、Task、Knowledge 和持久化复验，记录恢复点、差异、RPO/RTO、切换审批和恢复后观察结果。

**未通过时**　保持隔离和停写，根据日志及一致性结果选择下一可用恢复点。保留原库、原 bucket 与原卷直至变更关闭。

**放行条件**　应用实际版本、数据一致性与关键业务均已复验，客户变更负责人批准恢复正式流量并归档事故或变更记录。

## 附录 A｜部署命令与配置参考

本附录服务于正文各步骤。在指定站点终端替换示例值。测试与生产使用独立变更记录、kubeconfig 和配置目录。所有写操作前核对当前环境；渲染、Secret 与回退材料放入客户批准的受限位置，工单只留脱敏证据。

### A.1 校验版本、安装身份与集群

在同一 Bash 会话初始化。使用真实 AWS profile、目标和发布包，核对 `provenance.json` 的 commit、发布平台和镜像摘要。macOS 可用 `shasum -a 256 -c SHA256SUMS`。

```bash
set -euo pipefail
umask 077
export AWS_PROFILE='REPLACE_PROFILE'
EXPECTED_ACCOUNT='REPLACE_ACCOUNT_ID'
EKS_REGION='REPLACE_REGION'
EKS_CLUSTER='REPLACE_CLUSTER'
EKS_CONTEXT='REPLACE_UNIQUE_CONTEXT_ALIAS'
NS=fusion
RELEASE=fusion
TAG='vX.Y.Z'
ARTIFACT_DIR='/absolute/path/release'
SITE_DIR='/absolute/path/customer-site'
PUBLIC_URL='https://fusion.customer.example'
HELM_TIMEOUT=40m

mkdir -p "$SITE_DIR"
chmod 700 "$SITE_DIR"
export KUBECONFIG="$SITE_DIR/kubeconfig"
```

```bash
test "$(aws sts get-caller-identity --query Account --output text)" = "$EXPECTED_ACCOUNT"
aws eks describe-cluster --region "$EKS_REGION" --name "$EKS_CLUSTER" \
  --query 'cluster.{arn:arn,endpoint:endpoint,version:version}'
aws eks update-kubeconfig --region "$EKS_REGION" --name "$EKS_CLUSTER" \
  --alias "$EKS_CONTEXT" --kubeconfig "$KUBECONFIG"

k() { kubectl --context "$EKS_CONTEXT" "$@"; }
h() { helm --kube-context "$EKS_CONTEXT" --namespace "$NS" "$@"; }
k cluster-info
k get nodes -L kubernetes.io/arch,topology.kubernetes.io/zone

(cd "$ARTIFACT_DIR" && sha256sum -c SHA256SUMS)
tar -xzf "$ARTIFACT_DIR/fusion-source-$TAG.tar.gz" -C "$ARTIFACT_DIR"
SRC="$ARTIFACT_DIR/fusion-$TAG"
CHART="$ARTIFACT_DIR/fusion-harness-${TAG#v}.tgz"
IMAGES="$ARTIFACT_DIR/images.yaml"
helm show chart "$CHART"
```

确认集群和工件一致后，由授权的集群管理员核验 Controller、StorageClass 和 runtime。探针使用独立 namespace，在退出时清理自己的 Sandbox。使用客户仓库时，将 `IMAGES` 改为核对过的目标仓库清单。

```bash
k get storageclass gp3 -o yaml
k get runtimeclass gvisor -o yaml
k get crd sandboxes.agents.x-k8s.io
k -n agent-sandbox-system rollout status deployment/agent-sandbox-controller --timeout=5m
FUSION_KUBE_CONTEXT="$EKS_CONTEXT" FUSION_SANDBOX_RUNTIME_CLASS=gvisor \
  "$SRC/deploy/prerequisites/agent-sandbox/smoke-runtime.sh"
```

首次安装且目标 namespace 尚不存在时，由管理员执行 `k create namespace "$NS"`。已有 namespace 时先查 `h list` 与资源所有权，确认其属于预期站点。随后按已批准流程创建对应 Secret。

### A.2 站点 values 和 Secret 契约

在 `$SITE_DIR` 保存下列站点文件。顺序为 AWS preset、发布镜像清单、站点覆盖、私密覆盖、组件配置。若使用私有 Registry 的 Kubernetes 拉取凭据，在站点配置补充 `images.pullSecrets` 并验证节点能实际拉取。

**site.yaml**　示例以能从 Kubernetes TLS Secret 读取证书的 Ingress Controller 为前提。ALB/ACM 等入口按对应 Controller 的证书、监听器和目标类型配置；保持应用入口地址一致。已有站点复用稳定的 `sandbox.installationID`。

```yaml
publicURL: https://fusion.customer.example
sandbox:
  installationID: fusion-customer-prod
ingress:
  enabled: true
  className: REPLACE_INGRESS_CLASS
  host: fusion.customer.example
  tls:
    - hosts: [fusion.customer.example]
      secretName: fusion-public-tls
capabilityS3:
  existingSecret: fusion-capability-s3
knowledge:
  s3:
    existingSecret: fusion-knowledge-s3
memory:
  existingSecret: fusion-memory-auth
maas:
  enabled: false
```

**helm-private.yaml**　仅全新安装可通过 `python3 "$SRC/deploy/helm/prepare-values.py" "$SITE_DIR/helm-private.yaml"` 生成。文件含平台加密密钥和内置 PG 密码，权限保持 `0600`，客户按批准的密钥流程保存和备份。任何升级应从原私密配置取得所需值。

**components.yaml**　完成 Organization 初始化后，填实际 ID、受审查 LightRAG 镜像摘要和外部 Embedding 参数。此文件在完整安装与日常升级时使用。

```yaml
lightrag:
  required: true
  enabled: true
  image: registry.customer.example/fusion-lightrag:v1.5.6-namespace.3@sha256:REPLACE_DIGEST
  orgId: REPLACE_ORGANIZATION_ID
  existingSecret: fusion-lightrag-auth
  embedding:
    useBuiltin: false
    baseURL: https://embedding.customer.example/v1
    model: REPLACE_EMBEDDING_MODEL_ID
    dimensions: 1024  # 替换为实际向量维度
```

| 配置引用 | 关键字段与检查 |
| --- | --- |
| `capabilityS3.existingSecret` | `endpoint` 主机名，`secure` 为 `"1"`，`access-key`、`secret-key`、`bucket`、`region`、`prefix`。 |
| `knowledge.s3.existingSecret` | `endpoint` HTTPS 根 URL，`secure` 为 `"true"`，`access-key`、`secret-key`、`bucket`、`region`。 |
| `memory.existingSecret` | 至少 32 字符的 `project-memory-master`。 |
| `lightrag.existingSecret` | `postgres-password`、`api-key`、`model-bridge-token`、`operator-auth-accounts`、`operator-token-secret`、外部模式的 `embedding-api-key`，启用 VLM 时加 `vlm-api-key`。 |
| `postgresql.external.existingSecret` | 外部数据库场景使用 `database-url`；同时在组件配置填明确的 `lightrag.postgresql.host`、`database` 和必要的 `port`。DBA 预建 PG、角色、pgvector 及相应 schema。 |
| TLS 与镜像拉取 | 引用站点实际证书与镜像权限，确认 Secret 在正确 namespace，或按客户 Controller/节点角色方式挂接。 |

按模板渲染前可检查 Secret 对象、字段名称和版本引用。密钥验证通过实际业务调用完成，避免把 Secret 明文写入验收记录。 [对象存储配置](../../../deploy/helm/README.md#5-对象存储和-knowledge) · [组件技术配置](../../../deploy/helm/components/README.md)

### A.3 两段式安装命令

定义此次发布的配置覆盖。升级或更换包后重新执行本段定义，以新版变量重建数组。离线渲染输出保存在受限目录。

```bash
base_values=(-f "$SRC/deploy/helm/environments/aws.yaml" -f "$IMAGES"
  -f "$SITE_DIR/site.yaml" -f "$SITE_DIR/helm-private.yaml")
bootstrap_values=("${base_values[@]}" --set lightrag.required=false
  --set lightrag.enabled=false)
full_values=("${base_values[@]}" -f "$SITE_DIR/components.yaml")
wait_flags=(--wait --wait-for-jobs --timeout "$HELM_TIMEOUT")

render() {
  helm lint "$CHART" "$@"
  helm template "$RELEASE" "$CHART" --namespace "$NS" "$@" \
    > "$SITE_DIR/rendered.yaml"
}
```

只在首次安装基础平台时执行以下一组。先运行 render，复核正文 3.1 的检查点，再执行 upgrade。

```bash
render "${bootstrap_values[@]}"
h upgrade --install "$RELEASE" "$CHART" \
  "${bootstrap_values[@]}" "${wait_flags[@]}"
```

已完成初始化并配置真实 Organization 和模型后，再执行完整安装。将 render 和实际写入分开执行，核对 LightRAG 已启用及全部组件 Secret 引用后再升级。

```bash
render "${full_values[@]}"
h upgrade "$RELEASE" "$CHART" "${full_values[@]}" "${wait_flags[@]}"
```

### A.4 检查 release、实际镜像与接口

在基础与完整阶段各检查一次；第二阶段增加 Skill 参数检查，并执行正文业务验收。记录关键资源状态和脱敏输出。

```bash
h status "$RELEASE"
h history "$RELEASE"
k -n "$NS" get pods,pvc,jobs,ingress
k -n "$NS" wait --for=condition=complete job/fusion-runtime-catalog-sync --timeout=5m
k -n "$NS" get pods -o custom-columns=\
'NAME:.metadata.name,NODE:.spec.nodeName,IMAGE_IDS:.status.containerStatuses[*].imageID'
k -n "$NS" get pods -o custom-columns=\
'NAME:.metadata.name,INIT_IMAGE_IDS:.status.initContainerStatuses[*].imageID'
for endpoint in healthz readyz; do
  status=$(curl --silent --show-error -o /dev/null -w '%{http_code}' \
    "$PUBLIC_URL/$endpoint")
  printf '%s HTTP %s\n' "$endpoint" "$status"
  test "$status" = 200
done
```

完整阶段追加 Skill 参数检查。

```bash
"$SRC/deploy/tools/check-capability-materializer-deployment.sh" \
  --context "$EKS_CONTEXT" --namespace "$NS" --release "$RELEASE"
```

### A.5 升级预检、升级与回滚

升级前以目标新版本重新准备 `SRC`、`CHART`、`IMAGES`、values 数组。完成恢复点检查后执行离线渲染和联网 dry-run，复核现场差异再运行实际 upgrade；与附录 A.4 和正文 7.2 对照验收。dry-run 输出也按私密文件管理。

```bash
render "${full_values[@]}"
h upgrade "$RELEASE" "$CHART" "${full_values[@]}" \
  --dry-run=server --hide-secret > "$SITE_DIR/server-preview.txt"
h upgrade "$RELEASE" "$CHART" "${full_values[@]}" "${wait_flags[@]}"
```

确认旧应用与当前数据兼容、已判定回滚且目标为稳定 revision 时，先填写 `GOOD_REVISION`，再执行以下命令。检查是否适用 Runtime Catalog 回滚 Hook，缺少 Hook 的旧版按正文 7.3 处理。

```bash
h history "$RELEASE"
h rollback "$RELEASE" "$GOOD_REVISION" --wait --timeout "$HELM_TIMEOUT"
```

## 附录 B｜现场排障、证据与签收模板

### B.1 故障定位与复测

记录时间、影响范围、实际版本、事件及唯一标识。修正后保持原验收角色、样本和通过预期，复测并保存前后两次结果。

| 现象 | 先取哪项证据 | 修复后怎么复测 |
| --- | --- | --- |
| `ImagePullBackOff` | Pod 事件、引用摘要、目标平台、运行该 Pod 的节点 IAM 与 ECR/S3 网络 | 在同类节点用已批准 digest 实际拉取并运行，核对 imageID |
| PVC Pending / 卷挂载失败 | 消费 Pod 的调度事件、EBS CSI、配额、AZ 和 StorageClass | 同类节点的卷 Bound，重挂载后读回原校验值 |
| Sandbox 无法 Ready | Sandbox CR、Controller 和 Pod 事件、节点 CRI handler、节点选择 | 先复跑独立 Sandbox，再复跑真实 Task |
| Hook 失败 | `k -n "$NS" logs job/fusion-runtime-catalog-sync`、PG 连接、角色及历史 digest | Hook 完成，受管目录与目标摘要一致，验收新任务 |
| HTTPS 或登录失败 | DNS、TLS、Ingress 目标健康、管理平台地址和外部回调 | 从真实用户网络重新登录，检查角色与回调 |
| Task 模型失败 | 调用方、模型 ID、路由、凭据引用和脱敏请求 ID | 用同一角色、已批准模型以及预期输出复跑 |
| 知识索引或召回失败 | 组织 Runtime 绑定、对象读写、索引状态、PG、Embedding、授权 | 同一文档版本重新索引，复验实际 Recall 及权限结果 |
| 开发机恢复后丢文件 | 文件路径、启停时刻、PVC UID、卷挂载与备份记录 | 原有文件校验值一致，重跑启停用例 |

### B.2 变更与验收记录

**环境与版本登记**　复制以下字段到客户变更单。机密值只记引用。

| 记录项 | 现场填写 |
| --- | --- |
| 客户、环境、变更单、开始与截止时间 | ______ |
| AWS 账号、区域、EKS ARN、namespace、release | ______ |
| Release tag / commit、Chart 版本、旧/新 revision、镜像清单链接 | ______ |
| 组织、Workspace、生产地址、开通范围、Secret 引用 | ______ |
| 站点配置摘要、恢复点 ID、实测 RPO/RTO 与证据 | ______ |
| 部署负责人、业务验收人、数据负责人、回退决策人 | ______ |

**逐项验收记录**　每项保存实际动作、预期与结果，附日志、截图、请求标识或资源 ID。初始状态填未执行。不适用需有未开通或不在已签范围的依据。

| 编号 | 预期与必留证据 | 实测、结论与证据索引 |
| --- | --- | --- |
| 3.2 至 3.3 | 基础 revision、Hook、健康端点、Organization ID 及客户管理员登录 | ______ |
| 4.1 至 4.2 | 完整 revision、实际镜像、模型请求与向量维度、PVC 及遥测 | ______ |
| 5.1 | 目标角色允许与拒绝结果、Workspace ID | ______ |
| 5.2 | Task ID、Skill 证据、Sandbox 与网络允许/拒绝结果 | ______ |
| 5.3 | 开发机 ID、PVC UID、启停前后文件哈希 | ______ |
| 5.4 | 文档版本、Recall Evidence 与撤权结果 | ______ |
| 5.5 | 每项已启用功能的真实请求与结果 | ______ |
| 7.1 / 7.4 | 配对恢复点、隔离恢复结果、RPO/RTO 与业务复验 | ______ |

**签收与决策**　填写上线、继续受限观察、回滚或暂缓的实际结论，附生效时间、未决问题、复验条件和运维联系人，由客户变更负责人、客户平台与业务负责人、Fusion 交付负责人确认。若升级涉及生产数据，由数据负责人签核恢复与切换证据。

### B.3 实施参考

| 参考 | 仓库或官方入口 |
| --- | --- |
| Helm 云环境、发布包、数据与运行时目录 | [部署说明](../../../deploy/helm/README.md) · `deploy/helm/README.md` |
| 组件启用、数据库与凭据 | [组件 Helm 配置](../../../deploy/helm/components/README.md) · `deploy/helm/components/README.md` |
| Agent Sandbox 与实际节点 runtime | [前置和探针](../../../deploy/prerequisites/agent-sandbox/README.md) · `deploy/prerequisites/agent-sandbox/README.md` |
| 知识索引、权限与隔离恢复 | [LightRAG 与 Embedding 验收](embedding-runtime-delivery.md) · `context-kg/technical/operations/embedding-runtime-delivery.md` |
| AWS 连接及卷 | [kubeconfig](https://docs.aws.amazon.com/eks/latest/userguide/create-kubeconfig.html) · [EBS CSI](https://docs.aws.amazon.com/eks/latest/userguide/ebs-csi.html) |
