# SkyMythos 首期 AWS Marketplace BYOC 交付方案

## 1. 首期范围与交付链路

客户通过 **AWS 全球 Marketplace** 接受 Container Contract 的 Private Offer，在客户自己的 EKS 中运行 SkyMythos。我们提前发布标准 Helm Chart、应用镜像和安装说明。客户获得商品访问权之后，用自己的 AWS 身份获取 Chart，经 Helm 安装到目标集群。控制面、Sandbox、数据、模型凭据和运行费用都归客户账户。卖家通过 Partner Central 管商品、报价和订单，部署内的合同授权由 Fusion 向 AWS License Manager 核验。 [AWS 容器产品](https://docs.aws.amazon.com/marketplace/latest/userguide/container-based-products.html)

首单建议先锁定一个 AWS 商业区域、一套现有 EKS、一套 SkyMythos 和一个企业 Organization。参考环境为 EC2 节点、EBS CSI 与 `gp3`、能运行 `runsc` 的 gVisor Sandbox 节点、客户 S3 和 HTTPS 入口。商务默认按一档企业授权谈价，建议 12 个月合同，支持按月分期。产品 SKU、授权维度、期限及金额以获批商品和正式报价为准。客户使用自有 LLM 和 Embedding 的方案作为首选，按实际站点配置明确是否关闭默认开启的内置 MaaS。 [现有 AWS 预设](../deploy/helm/environments/aws.yaml) · [模型网关配置](../deploy/helm/maas.md) · [Private Offer 分期](https://docs.aws.amazon.com/marketplace/latest/userguide/installment-plans.html)

```mermaid
flowchart LR
  R["卖家构建并发布版本"] --> E["Marketplace ECR<br/>Chart 和镜像"]
  A["客户 A 账号接受报价"] --> L["AWS 生成合同许可"]
  L --> B["部署账号 B 激活许可"]
  B --> H["客户管理员用 Helm 安装"]
  E --> H
  H --> K["客户 EKS 节点拉取镜像"]
  E --> K
  K --> F["Fusion 校验许可并运行"]
  L --> F
```

A 和 B 可以是同一账号。拆分时按同一个客户 AWS Organization 内的跨账户授予设计，首单前确认组织设置与实际账户权限。 [AWS 许可证共享](https://docs.aws.amazon.com/marketplace/latest/buyerguide/sharing-licenses.html)

## 2. 用到的 AWS 产品与控制台

| 产品 | 所属账号 | 用途与页面 |
| --- | --- | --- |
| **AWS Partner Central / AWS Marketplace** | 卖家 | 注册、建 Container 商品、发布版本、发 Private Offer、查 Agreement。进入 `Build → Products and services`，部分界面为 `Build → Server`。报价入口为 `Sell → Private offers`，或 `Offers → Private offers`。 [Partner Central 控制台](https://us-east-1.console.aws.amazon.com/partnercentral/home) · [导航说明](https://docs.aws.amazon.com/marketplace/latest/userguide/navigating-aws-partner-central.html) |
| **AWS Marketplace** | 客户采购账号及获权的部署账号 | `Private offers → Available offers` 查看报价，`Manage subscriptions` 查看合同和商品入口，从商品进入配置及 Launch。 [买家控制台](https://console.aws.amazon.com/marketplace) · [买家报价页](https://docs.aws.amazon.com/marketplace/latest/buyerguide/private-offers-page.html) |
| **Marketplace 管理的 Amazon ECR** | AWS 管理；卖家发布，获权买家读取 | 保存 OCI Chart 与容器镜像。卖家在商品 `Delivery → Repositories` 或 `Request changes → Add repositories` 操作。客户从 Launch 指引取实际 Registry 和 Chart URI。 [建仓与上传](https://docs.aws.amazon.com/marketplace/latest/userguide/container-add-version.html) |
| **AWS License Manager / AWS Organizations** | 客户 | 管理合同许可；采购与部署分账户时分发给部署账号。进入 `Granted licenses → My licenses`，首次组织共享按 `Settings → Managed licenses` 和 Marketplace 指引配置。 [License Manager 控制台](https://console.aws.amazon.com/license-manager/) · [组织共享设置](https://docs.aws.amazon.com/license-manager/latest/userguide/settings-managed-licenses.html) |
| **Amazon EKS / EC2 / EBS** | 客户 | 运行应用和 Sandbox。打开目标集群的 `Access`、`Compute`、`Add-ons`，配置安装身份、EC2 节点和 EBS CSI。 `gp3` StorageClass、Agent Sandbox 和 RuntimeClass 由集群管理员准备。 [EKS 控制台](https://console.aws.amazon.com/eks/home) · [EBS CSI](https://docs.aws.amazon.com/eks/latest/userguide/ebs-csi.html) |
| **AWS IAM / AWS STS** | 客户为主，卖家另有发布角色 | 安装人员、节点和工作负载使用不同角色。`IAM → Roles` 管能力，`IAM → Identity providers` 管 EKS OIDC。STS 为 IRSA 提供短期凭据。 [IAM 控制台](https://console.aws.amazon.com/iam/) · [IRSA 配置](https://docs.aws.amazon.com/eks/latest/userguide/associate-service-account-role.html) |
| **Amazon S3 / Amazon VPC** | 客户 | `S3 → Buckets` 准备能力和知识对象存储；`VPC → Endpoints` 按私网策略提供 ECR、S3、STS 及 License Manager 的连通。HTTPS 复用客户已有 Ingress、证书及域名。 [S3 控制台](https://s3.console.aws.amazon.com/s3/) · [VPC 控制台](https://console.aws.amazon.com/vpc/home) |
| **AWS Billing and Cost Management** | 客户付款账号 | 在 `Bills` 核对 Marketplace 软件费用与约定的开票日，EKS、EC2、EBS 等资源费用按客户用量结算。 [Billing 控制台](https://console.aws.amazon.com/costmanagement/) · [Marketplace 付款方式](https://docs.aws.amazon.com/marketplace/latest/buyerguide/buyer-paying-for-products.html) |

卖家入口采用当前 AWS 官方导航。实际菜单名称会随账号权限和门户迁移状态变化，优先按产品页的 `Delivery`、`Procurement`、`Change history` 定位。缺少权限或出现上架、报价阻塞时，卖家从 Partner Central 支持入口按商品 ID、报价 ID 或变更请求 ID 提单。 [Partner Central 与 Marketplace Support](https://us-east-1.console.aws.amazon.com/partnercentral/support) · [AWS 支持分工](https://docs.aws.amazon.com/marketplace/latest/userguide/getting-support.html)

## 3. 卖家实施顺序

### 3.1 完成卖家注册并建立商品

1. **商务和财务**选定真实签约主体及卖家 AWS 账号。从全球 Marketplace **Register now** 进入 Partner Central，完成身份和主体核验，在 `Settings → Profiles` 完善公开资料。通过 `Settings → Tax and invoices` 完成税务访谈，经 `Payment information` 或 `Payment details` 完成银行验证、币种和打款方式设置。适用情况下完成 `KYC`。以卖家门户可提交付费商品为通过条件。 [平台注册入口](https://aws.amazon.com/partners/marketplace/) · [付费卖家资格](https://docs.aws.amazon.com/marketplace/latest/userguide/seller-eligibility.html) · [税务](https://docs.aws.amazon.com/marketplace/latest/userguide/provide-tax-information.html) · [银行与收款](https://docs.aws.amazon.com/marketplace/latest/userguide/set-disbursement-preferences.html)
2. **商品运营**在 Partner Central 打开 `Build → Products and services → Create product`，在服务器商品入口选择 `Container`。若页面显示 `Build → Server`，从 `Create server product → Container` 创建，保存 Product ID 和 Product Code。合同校验使用 **Product ID 作为 License Manager 的 Product SKU**。将标识与卖家账号、商品名和支持联系人一并记入发布记录。 [创建 Container 商品](https://docs.aws.amazon.com/marketplace/latest/userguide/container-product-getting-started.html) · [合同授权集成](https://docs.aws.amazon.com/marketplace/latest/userguide/container-license-manager-integration.html)
3. 在商品向导填产品名、概要、详细用法、分类、Logo、支持入口、EULA/退款政策、购买可用范围。`Procurement` 选 **Contract**。首版建议只建一档企业授权，维度 API 标识和显示名称在写校验前由产品及商务确认。交付条件、节点和模型依赖写入使用说明。把商品从草稿推进到可添加初始版本及白名单测试的状态，跟踪 `Change history` 的状态与错误。 [容器商品初始上架](https://docs.aws.amazon.com/marketplace/latest/userguide/container-product-getting-started.html) · [配置容器合同维度](https://docs.aws.amazon.com/marketplace/latest/userguide/container-pricing.html)

### 3.2 改造发布工件、镜像和 Chart

| 改造 | 具体做法 | 代码或验收入口 |
| --- | --- | --- |
| 生成发布清单 | 复用现有 Release 的 tag、构建、冒烟与 provenance。Marketplace 发布阶段额外记录每个工件的来源引用与 digest、目标仓库与实际 digest、架构、Chart SemVer 和商品版本。构建仍以确认的源码提交为输入。 | [现有 Release 流程](../deploy/helm/README.md#release-发布包) · [发布工作流](../.github/workflows/release.yml) |
| 枚举必需镜像 | 用目标客户 values 渲染 Chart，并逐一覆盖应用容器、initContainer、sidecar、Job、Hook。额外核对 Runtime Catalog 和动态 Sandbox 创建，覆盖任务/开发机镜像，以及启用的 Automation、Skill 物化、知识组件和模型准备 Job。Agent Sandbox Controller 等集群级前置镜像也纳入依赖审核，由 AWS 确认商品工件和买家集群前置的边界。 | [现有 Chart values](../deploy/helm/fusion-harness/values.yaml) · [运行时目录同步 Hook](../deploy/helm/fusion-harness/templates/runtime-catalog-sync.yaml) · [Agent Sandbox 前置](../deploy/prerequisites/agent-sandbox/README.md) |
| 生成 Marketplace Chart | 从同一个 `fusion-harness` Chart 生成交付包，复用 AWS 环境参数。商品镜像引用从 `values.yaml` 提供，模板用标准 Helm 引用，覆盖 AWS 区域替换和当前 Chart 的 digest 校验。站点参数使用 `values.customer.yaml` 覆盖，商品镜像随版本发布。先确认 Marketplace 支持的引用格式与现有 `repository@sha256:…` 写法能共同通过审核，提交时用真实目标 ECR 地址渲染核对。 | [AWS Helm 镜像结构要求](https://docs.aws.amazon.com/marketplace/latest/userguide/container-product-policies.html#helm-chart-structure-requirements) · [现有 EKS 安装入口](../deploy/helm/README.md#4-阿里云-ack--aws-eks-与其他云) |
| 生成可安装说明 | 随商品版本交付客户配置样例、EKS 前置检查、依赖安装步骤和升级恢复说明。现有 Chart 的新装过程先初始化真实 Organization，LightRAG 需要 `lightrag.orgId`。首版沿用两段式安装，先带有效商用许可启动基础平台并初始化组织，再用同一版本和同一 release 启用 LightRAG 并配置外部 Embedding。 | [组件安装和 LightRAG 配置](../deploy/helm/components/README.md) |

**上传与版本注册**由卖家发布角色执行：

1. 商品 `Delivery → Repositories → Add repositories`，或 `Build → Server → 选中商品 → Request changes → Add repositories`。按工件创建 Marketplace 仓库，Chart 仓库末段必须与 Chart 名 `fusion-harness` 一致。保存门户分配的实际 Registry 和仓库 URI。 [AWS 创建仓库及命名规则](https://docs.aws.amazon.com/marketplace/latest/userguide/container-add-version.html)
2. 在 `Upload container images to repository / View push commands` 取得上传命令。先逐个上传镜像并回读目标摘要。下面是单一目标架构的示例。`MP_REGISTRY`、`MP_REGISTRY_ID` 和仓库名取自门户，`TARGET_IMAGE_TAG_REF` 由完整目标仓库 URI 和 `RELEASE_TAG` 组成，来源取发布清单中的 digest 引用。多架构工件用保留所需 manifest 的发布工具复制，并逐个验证目标架构。 [Marketplace 镜像上传](https://docs.aws.amazon.com/marketplace/latest/userguide/container-add-version.html)

   ```bash
   set -euo pipefail
   export AWS_PROFILE="$SELLER_PROFILE"
   aws sts get-caller-identity

   aws ecr get-login-password --region "$MP_REGISTRY_REGION" |
     docker login "$MP_REGISTRY" --username AWS --password-stdin
   docker pull --platform "$TARGET_PLATFORM" "$SOURCE_IMAGE_DIGEST_REF"
   docker tag "$SOURCE_IMAGE_DIGEST_REF" "$TARGET_IMAGE_TAG_REF"
   docker push "$TARGET_IMAGE_TAG_REF"
   aws ecr describe-images --region "$MP_REGISTRY_REGION" \
     --registry-id "$MP_REGISTRY_ID" --repository-name "$TARGET_IMAGE_REPOSITORY" \
     --image-ids "imageTag=$RELEASE_TAG" --query 'imageDetails[0].imageDigest' --output text
   ```

3. 用目标 digest 生成准备打包的 Chart 目录，以应用默认值、基础启动值和完整组件值分别执行 `helm lint` 和 `helm template`。对照渲染及动态运行目录抓取的镜像清单，核对全量目标镜像与商品仓库一致。通过后打包并推送。`MP_CHART_OCI_PARENT` 含 `oci://` 前缀，尾部到 Chart 仓库的父路径，Helm 会按 Chart 名和 SemVer 生成工件路径及 tag。 [ECR 推送 OCI Chart](https://docs.aws.amazon.com/AmazonECR/latest/userguide/push-oci-artifact.html)

   ```bash
   set -euo pipefail
   export AWS_PROFILE="$SELLER_PROFILE"
   helm lint "$MP_CHART_DIR" -f "$VALIDATION_VALUES"
   helm template fusion "$MP_CHART_DIR" --namespace fusion --include-crds \
     -f "$VALIDATION_VALUES" > "$RENDERED_MANIFEST"
   helm package "$MP_CHART_DIR" --version "$CHART_VERSION" \
     --app-version "$RELEASE_TAG" --destination "$PACKAGE_DIR"

   aws ecr get-login-password --region "$MP_REGISTRY_REGION" |
     helm registry login "$MP_REGISTRY" --username AWS --password-stdin
   helm push "$PACKAGE_DIR/fusion-harness-$CHART_VERSION.tgz" "$MP_CHART_OCI_PARENT"
   ```

4. 商品 `Delivery → Versions → Add version` 或 `Request changes → Add new version`，填版本名、发布说明、交付方式 **Helm chart**、支持服务 **Amazon EKS**、OCI Chart URI、全部镜像 URI、安装命名空间 `fusion` 和安装说明。通过 `Change history` 确认请求完成，并核对 AWS 扫描和商品校验结果。区域化验证采用 Launch 页实际下发的镜像引用。 [添加 Helm 交付版本](https://docs.aws.amazon.com/marketplace/latest/userguide/container-add-version.html)

### 3.3 实现合同授权和 AWS 资源访问

1. 在 Control Plane 内新增部署级授权模块，由现有 bootstrap 生命周期装配。使用 AWS SDK 默认凭据链和 EKS IRSA，依据受信商品 SKU、AWS Marketplace 签发者以及约定的授权维度调用 `CheckoutLicense`。建议采用一档授权对应一个 tier，具体维度标识及校验请求以实际 AWS 商品测试许可为准。首次查询后按 AWS 建议每 15 分钟重核验，按超时和限流退避。使用同一次调用的 `ClientToken` 处理重试。 [AWS 容器许可模型](https://docs.aws.amazon.com/marketplace/latest/userguide/container-license-manager-integration.html) · [CheckoutLicense API](https://docs.aws.amazon.com/license-manager/latest/APIReference/API_CheckoutLicense.html) · [Control Plane 生命周期入口](../components/control-plane/internal/bootstrap/application/lifecycle.go)
2. 持久化部署级最近成功核验、许可标识、权益和已知有效期。多副本共用状态并串行刷新。`CheckoutLicense.Expiration` 表示该次 checkout 的有效期，合同到期信息读取 `GetLicense.Validity.End`。诊断状态区分有效、未获得权益、明确失效、配置错误和临时不可用。建议只在已成功核验且仍处于允许的有效区间内使用有界宽限。许可恢复后由下一次核验重新放行。 [GetLicense API](https://docs.aws.amazon.com/license-manager/latest/APIReference/API_GetLicense.html)
3. 将同一个授权判断接入服务端新执行受理，覆盖聊天、任务、Automation 的手动/定时/Webhook 路径和开发机启动。对明确失效的许可暂停新执行，保留管理员登录、诊断、已有数据与导出。核对已入队未开始的工作在实际派发前仍受同一授权判断，保留既有幂等回执与在途工作生命周期。 [Chat StartTurn](../components/control-plane/internal/bot/chat/service.go) · [任务受理](../components/control-plane/internal/bot/task/orchestration/creation.go) · [Automation Service](../components/control-plane/internal/agents/service.go) · [Automation 事件受理](../components/control-plane/internal/agents/admission.go)
4. 在 Helm 中为现有 `fusion-control-plane` ServiceAccount 提供 IRSA 角色挂接，显式传入 License Manager 区域和经发布确认的商品配置。客户配置角色 ARN，发布方维护商品身份。运行角色只允许实际使用的 `license-manager:CheckoutLicense` 以及读取状态时的 `license-manager:GetLicense`。账号授权和 API 权限分别验证。采用无数量的 tier 时，开发阶段按具体合同接口确定是否还需消费相关操作。 [License Manager IAM 动作表](https://docs.aws.amazon.com/service-authorization/latest/reference/list_license-manager.html) · [现有 Control Plane 部署](../deploy/helm/fusion-harness/templates/core.yaml)
5. **适配 AWS S3 的角色凭据。** 已确认能力 Blob、知识原文和需求快照客户端依赖静态密钥，LightRAG 模板也从 Secret 注入固定字段。为 AWS 交付增加显式角色凭据模式，逐项检查控制面、LightRAG、快照、产物和 Runner 的实际 AWS 调用链，使用可自动刷新的短期凭据。有预签名、对象复制或短期授权下发的路径，验证会话令牌、过期和 bucket/prefix 权限。客户预建 bucket，应用运行角色按照实际操作赋权。客户可选用现有非 AWS S3 兼容部署模式。 [能力 S3 实现](../components/control-plane/internal/asset/capability/registry/s3_blob.go) · [知识原文 S3 实现](../components/control-plane/internal/knowledge/source_store.go) · [需求快照 S3 实现](../libraries/requirementsnapshot/s3.go) · [LightRAG S3 注入](../deploy/helm/fusion-harness/templates/lightrag.yaml)

**在卖家支持开商品预审**时提交依赖清单与一份实际渲染的 Chart。请 Managed Catalog Operations 确认镜像引用与区域化、S3 角色凭据、现有 Console/组件/数据库认证方式和客户模型网关的支持边界。按审核结论调整首发配置。镜像检查、本地测试和真实 Marketplace 许可联调各自留证。 [AWS 容器安全和依赖政策](https://docs.aws.amazon.com/marketplace/latest/userguide/container-product-policies.html) · [卖家支持入口](https://us-east-1.console.aws.amazon.com/partnercentral/support)

工程按四个变更交付，便于逐项验证：

| 变更 | 落点 | 合入前证据 |
| --- | --- | --- |
| 许可证服务 | 建议新增 `components/control-plane/internal/licensing`，由 bootstrap 管理刷新任务，PostgreSQL 保存部署级结果。为管理员提供只读状态，含商品、最近校验、到期时间及可诊断错误。 | 首次无授权、过期、限流、角色错误、续订和多副本重启用例通过。一次刷新失败不得覆盖最后一次成功校验时间。 |
| 业务受理 | 通过小接口把同一许可判断注入聊天、任务、Agents 和开发环境服务。 | 分别从 API、定时和 Webhook 跑创建路径，核对拒绝发生在创建新执行前，已受理请求的幂等重试可回读原回执。 |
| AWS S3 与 IRSA | 修改应用 S3 客户端装配、LightRAG 镜像和 Helm 的 ServiceAccount/Secret 配置。AWS 模式以客户预建 bucket 和角色凭据启动。 | 用各组件实际角色做上传、落库、召回和下载验证，覆盖 STS 凭据刷新，以及现有 S3 兼容安装回归。 |
| Marketplace 打包 | 向现有 Release 产物增加面向 Marketplace 的发布步骤，在工程联调阶段由卖家发布角色触发。 | 源码提交、目标镜像摘要、Chart 版本、商品版本一一可查，独立买家在空缓存 EKS 能完成安装。 |

### 3.4 测试商品与发出正式报价

1. 将初始版本推进到 `Limited`，在目标商品的可见性或 allowlist 入口授权独立测试买家。用买家文档和该状态允许的测试订阅跑 Chart、镜像和真实许可。AWS 对 Private Offer 有卖家资格前置条件，官方说明要求至少一个有效的公开商品；若 Limited 阶段也需要私有报价，先由 Private Offer Success Team 核实测试方式及白名单。正式首单按支持团队确认的可售状态及流程发出。 [Limited 测试与发布](https://docs.aws.amazon.com/marketplace/latest/userguide/test-release-product.html) · [Private Offer 前置](https://docs.aws.amazon.com/marketplace/latest/userguide/creating-private-offer.html) · [Limited 私有报价 FAQ](https://docs.aws.amazon.com/marketplace/latest/userguide/private-offer-faq.html)
2. 通过商品 `Update visibility / Publish` 完成 AWS 审核。需要公开可发现、议价成交的策略时，按容器合同的价格可见性规则与 AWS 核实。处理测试订阅后再变更公开价格可见性。 [价格可见性](https://docs.aws.amazon.com/marketplace/latest/userguide/update-pricing-visibility.html)
3. 商务进入 `Sell → Private offers → Create private offer`，选自己的 Container 商品。顺序填写报价名称、目的、**报价接受截止时间**、**合同期限**、授权维度和数量、价格、币种、买家 AWS Account ID、EULA 及协议附件。首单如采用年度按月付，选择 `Contract pricing with installment plan → Monthly`，校对总价、首期金额和每期日期。按已确认的成交条款创建报价。 [创建和发送报价](https://docs.aws.amazon.com/marketplace/latest/userguide/creating-private-offer.html) · [分期选项](https://docs.aws.amazon.com/marketplace/latest/userguide/installment-plans.html)
4. 报价状态为 `Active` 后，从 `Actions → Copy Offer URL` 取得买家链接。发给采购账号 A 的对接人，同时提供部署手册、首发版本和支持入口。**成交以卖家 `Agreements` 出现关联协议为准**，并记录 Offer ID、Agreement ID、购买账号、部署账号、目标区域、合同生效时间和上线版本。 [报价与合同状态](https://docs.aws.amazon.com/marketplace/latest/userguide/private-offers-overview.html)

## 4. 买家从采购到部署

### 4.1 账号 A 接受报价，账号 B 取得商品权限

1. 采购管理员在 A 登录 [Marketplace 买家控制台](https://console.aws.amazon.com/marketplace)，打开卖家发来的 Offer URL，或在 `Private offers → Available offers` 选择对应 Offer ID。核对卖家、期限、价格和每期付款日期，接受后在 `Manage subscriptions` 打开关联协议。客户若启用 Private Marketplace，需由其管理员批准该商品。 [买家接受报价](https://docs.aws.amazon.com/marketplace/latest/buyerguide/buyer-private-offers-subscribing.html) · [查看订阅](https://docs.aws.amazon.com/marketplace/latest/buyerguide/buyer-managing-subscriptions.html)
2. 如果 A 同时是部署账号，确认合同许可已可用后继续。如果使用 B 部署，客户 License 管理员按 [共享订阅前置条件](https://docs.aws.amazon.com/marketplace/latest/buyerguide/sharing-licenses.html) 启用组织共享。进入 [License Manager](https://console.aws.amazon.com/license-manager/) 的 `Granted licenses → My licenses`，打开对应商品许可，在 `Grants → Create grant` 填 B 的账号 ID。切到 B 按实际组织设置接受并激活，确认对应 grant 为 `Active`。 [分发许可](https://docs.aws.amazon.com/license-manager/latest/userguide/distribute-entitlement.html) · [接受与激活](https://docs.aws.amazon.com/license-manager/latest/userguide/grant-acceptance.html)
3. 在 B 登录 Marketplace，确认商品可用，依次进入 `Continue to Configuration → Helm chart → Amazon managed Kubernetes → Launch on existing cluster`。保存 Launch 页给出的交付版本、OCI Chart URI、Registry、镜像 URI、支持区域和安装命名空间。若此处看不到版本，先核对订阅、grant 激活、账号、目标区域及客户私有市场配置。 [EKS Helm 交付步骤](https://docs.aws.amazon.com/marketplace/latest/buyerguide/buyer-launch-container-helm.html)

### 4.2 买家配置三类 IAM 身份

| 身份 | 在哪里配置 | 权限与验证 |
| --- | --- | --- |
| **安装人员或客户 CI** | B 的 `IAM → Roles`；目标集群 `EKS → Clusters → 集群 → Access` | 角色需能描述目标 EKS、获取 ECR 登录令牌并读商品 Chart。集群采用 Access Entries 时创建 `Standard` 条目并关联安装所需的访问范围，或对接现有 Kubernetes RBAC。先根据实际渲染结果确定集群级资源及授权，由集群管理员负责装配该部分。用客户安装角色验证 `helm pull` 和集群访问。 |
| **EKS 节点角色** | B 的 `EKS → Clusters → 集群 → Compute → 节点组` 查角色，在 `IAM → Roles` 核对权限 | Control Plane 与 Sandbox 所在 EC2 节点需允许 ECR 拉取。典型操作包括 `ecr:GetAuthorizationToken`、`ecr:BatchGetImage`、`ecr:GetDownloadUrlForLayer`，按 AWS 节点指南及实际仓库范围配置。Marketplace 的订阅访问权在 B，节点权限在节点角色。两类节点都用空缓存启动实际 Pod。 |
| **Fusion 工作负载角色** | B 的 `IAM → Identity providers` 与 `Roles` | 在 EKS 集群详情取 OIDC issuer URL。没有对应 IAM OIDC provider 时创建，Audience 填 `sts.amazonaws.com`。用 `Web identity` 创建角色，限定 `aud=sts.amazonaws.com` 和实际 subject `system:serviceaccount:fusion:fusion-control-plane`。首期用 `fusion` 作为命名空间；变更时同步信任条件。通过 Chart 注解 `eks.amazonaws.com/role-arn` 绑定实际 ServiceAccount。授权 API、S3 和可选 KMS 的权限按该工作负载实际使用范围配置，LightRAG 等直接调用 AWS 的组件按其自己的 ServiceAccount 授权。 |

Helm 客户端登录只给当前终端下载 Chart。kubelet 使用节点角色拉镜像，运行中的应用通过 IRSA 调用 AWS。卖家从 Marketplace 上架流程取得发布权限，买家使用产品订阅和自己的 IAM 角色读取。 [EKS Access Entries](https://docs.aws.amazon.com/eks/latest/userguide/creating-access-entries.html) · [节点访问 ECR](https://docs.aws.amazon.com/AmazonECR/latest/userguide/ECR_on_EKS.html) · [创建 OIDC Provider](https://docs.aws.amazon.com/eks/latest/userguide/enable-iam-roles-for-service-accounts.html) · [绑定 IRSA](https://docs.aws.amazon.com/eks/latest/userguide/associate-service-account-role.html)

### 4.3 客户准备 EKS、网络和存储

| 项目 | 客户执行动作 | 预检证据 |
| --- | --- | --- |
| **目标集群与节点** | EKS 选实际区域，记录集群名、Kubernetes 版本、节点架构和节点组。采用现有经验证的 EC2 节点；为 Sandbox 准备已经安装并配置 `runsc` 的节点，确保对应 RuntimeClass 能调度到这些节点。 | 报价记录中的账号、集群 ARN、节点架构一致。Agent Sandbox Controller 创建真实 Sandbox Pod，节点运行时证据表明使用 gVisor。 |
| **Kubernetes 存储** | 集群 `Add-ons → Get more add-ons` 查找 Amazon EBS CSI driver，复用现有兼容驱动并核对其 IAM。集群管理员提供 `ebs.csi.aws.com` 的 `gp3` StorageClass，使用 `WaitForFirstConsumer`，并按客户数据保留策略设定回收策略。 | 在目标调度条件下创建 PVC 和测试 Pod，卷成功挂载并在 Pod 重建后可读。EKS Auto Mode 用不同 provisioner，Fargate 走其他存储和运行时方案，均需要独立验证。 |
| **对象存储和数据服务** | 在 `S3 → Buckets` 准备能力与知识存储，保持私有访问和客户的加密策略，将 bucket/prefix/region 给安装方。数据库首选首单确认的架构，参考现有内置 PostgreSQL 配置；客户要求外置 Amazon RDS for PostgreSQL 时，确认扩展、连接权限、LightRAG schema 和恢复能力后选用。 | 用实际 Pod 角色验证对象写入、读取、删除或签名下载，并用实际数据库身份验证权限、扩展和建库路径。 |
| **网络、域名和证书** | 客户已有 Ingress Controller，提供 Ingress class、域名及证书。私有子网在 VPC 配置可用的出站路径。采用 PrivateLink 时逐项核对 ECR API/DKR、S3 镜像层访问、STS、License Manager 及业务网络路径。 | 安装终端能访问 EKS API。节点能拉 Marketplace 镜像，控制面能用 IRSA 调用 License Manager，Sandbox 访问许可范围内的 Git、模型和存储端点。实际测试网络策略执行结果。 |
| **模型和应用配置** | 客户提供 HTTPS LLM/Embedding 网关、模型标识和凭据。首单用外部模型路径时，站点配置按前置复核选择关闭内置 MaaS。客户按手册预建 Secret，values 填名称、非敏感站点参数和角色 ARN。 | LLM 返回真实结果，Embedding 返回与配置模型匹配的非空向量。管理员经 HTTPS 登录，域名和证书有效。 |

[仓库 EKS 前置说明](../deploy/helm/README.md#1-集群前置条件) · [Agent Sandbox 前置](../deploy/prerequisites/agent-sandbox/README.md) · [EBS CSI Add-on](https://docs.aws.amazon.com/eks/latest/userguide/ebs-csi.html) · [ECR 私网访问](https://docs.aws.amazon.com/AmazonECR/latest/userguide/vpc-endpoints.html) · [License Manager 私网访问](https://docs.aws.amazon.com/license-manager/latest/userguide/interface-vpc-endpoints.html)

**客户当前没有 gVisor 节点时**，先在打样账户以兼容的 EKS 节点镜像制作测试 AMI，固定 `runsc` 和 shim 版本，按节点 containerd 版本注册对应 handler。在 `EC2 → Launch Templates` 创建引用该 AMI 的模板并提供适配的节点 bootstrap，在 `EKS → 集群 → Compute → Node groups → Add node group` 选择模板的已验证版本、子网和节点角色。随后配置 Sandbox RuntimeClass 的节点选择规则，安装固定版本的 Agent Sandbox CRD 和 Controller。在真实 Sandbox Pod 上核对调度节点、挂载和运行时，再将该配置列入支持矩阵。已有匹配节点组的客户可直接复用并完成相同实测。 [EKS 自定义 AMI](https://docs.aws.amazon.com/eks/latest/userguide/launch-templates.html) · [EKS 节点组](https://docs.aws.amazon.com/eks/latest/userguide/create-managed-node-group.html) · [gVisor containerd 说明](https://gvisor.dev/docs/user_guide/containerd/quick_start/)

### 4.4 下载 Chart，预检并安装

以下命令用于首单手册。先由客户集群管理员完成 4.3 的前置与预检，并创建 `fusion` 命名空间。客户在能访问集群 API 的 Bash 终端执行，并从 Launch 指引取 `CHART_OCI_URI`、`CHART_VERSION`、`REGISTRY` 与对应 `REGISTRY_REGION`。`DEPLOY_PROFILE` 指向 B 的客户安装身份。下例使用 `NAMESPACE=fusion`，需与 IRSA 和交付选项一致。模板文件为本方案拟交付物。 [ECR Helm 安装](https://docs.aws.amazon.com/AmazonECR/latest/userguide/using-helm-charts-eks.html) · [现有 EKS 安装入口](../deploy/helm/README.md#4-阿里云-ack--aws-eks-与其他云)

```bash
set -euo pipefail
export AWS_PROFILE="$DEPLOY_PROFILE"

# 取得的账号号必须与已获授权的部署账号 B 一致。
actual_account="$(aws sts get-caller-identity --query Account --output text)"
test "$actual_account" = "$DEPLOY_ACCOUNT_ID"

aws eks update-kubeconfig --region "$EKS_REGION" --name "$EKS_CLUSTER" \
  --alias "$EKS_CONTEXT"
kubectl --context "$EKS_CONTEXT" auth can-i create deployments -n "$NAMESPACE"

aws ecr get-login-password --region "$REGISTRY_REGION" |
  helm registry login "$REGISTRY" --username AWS --password-stdin

ARTIFACT_DIR="$(mktemp -d)"
helm pull "$CHART_OCI_URI" --version "$CHART_VERSION" --destination "$ARTIFACT_DIR"
chart="$ARTIFACT_DIR/fusion-harness-$CHART_VERSION.tgz"

# 站点预检通过后安装基础平台。客户管理员会在该版本上初始化 Organization。
helm upgrade --install fusion "$chart" --kube-context "$EKS_CONTEXT" \
  --namespace "$NAMESPACE" -f values.customer.yaml \
  -f values.bootstrap.yaml --wait --wait-for-jobs --timeout 15m
helm status fusion --kube-context "$EKS_CONTEXT" --namespace "$NAMESPACE"
```

先确认客户管理员可登录并取得真实 Organization ID，完成外部模型配置和许可核验。然后准备 `values.components.yaml`，填 `lightrag.orgId`、组件 Secret 引用和所选的 Embedding 方式，使用同一 Chart 和 release 完成第二段安装。`ARTIFACT_DIR` 指向上一步下载目录，实际等待时间按该站点维护手册指定。 [LightRAG 安装顺序](../deploy/helm/components/README.md)

```bash
set -euo pipefail
export AWS_PROFILE="$DEPLOY_PROFILE"

helm upgrade --install fusion "$ARTIFACT_DIR/fusion-harness-$CHART_VERSION.tgz" \
  --kube-context "$EKS_CONTEXT" --namespace "$NAMESPACE" \
  -f values.customer.yaml -f values.components.yaml \
  --wait --wait-for-jobs --timeout 40m

kubectl --context "$EKS_CONTEXT" -n "$NAMESPACE" get pods \
  -o custom-columns='NAME:.metadata.name,NODE:.spec.nodeName,IMAGE_IDS:.status.containerStatuses[*].imageID,INIT_IMAGE_IDS:.status.initContainerStatuses[*].imageID'
```

| 现场现象 | 先查哪里 |
| --- | --- |
| 报价链接打不开或看不到交付选项 | A 是否是报价目标、报价是否在有效期、客户 Private Marketplace、B 的 grant 激活及商品区域。 |
| `helm pull` 返回 `401/403` | B 的有效订阅、安装角色的 ECR 权限、Registry 所属区域以及当前登录身份。 |
| `ImagePullBackOff` | `kubectl describe pod` 中的实际镜像 URI、对应节点角色、ECR/S3 网络和镜像架构。对照是普通节点还是 Sandbox 节点。 |
| 存储或 Sandbox 启动失败 | 先查 PVC 状态、可用区与 CSI 事件，再查 Agent Sandbox Controller 事件和实际节点的 `runsc` handler。 |
| 许可或 AWS 数据访问报错 | 查该 Pod 的 ServiceAccount、OIDC trust、IRSA 角色和 API 端点。按错误来源继续核对 grant、商品 SKU、bucket/prefix 及需要的对象权限。 |

## 5. 首单验收与上线顺序

### 5.1 并行准备和上线顺序

1. **立项后同时启动商务和工程。** 商务完成卖家注册、确认首单客户账号/区域与可售要求。工程清点工件、认证和 AWS S3 调用链，准备真实 Helm 渲染结果，由 MCO 核实上架依赖与商品适配问题。
2. **独立环境打样。** 完成角色凭据、授权与 Chart 改造。用固定候选版本运行 Helm 渲染和仓库回归，验证工作负载身份与现有非 Marketplace 安装路径。在独立 EKS 上实跑完整业务。复用 `deploy/helm/test-chart.py`、`deploy/helm/test-runtime-catalog-sync.py` 以及现有 EKS/业务验证入口。License Manager 的本地故障测试与真实 AWS 许可测试分别留证。 [Chart 校验](../deploy/helm/test-chart.py) · [运行时目录测试](../deploy/helm/test-runtime-catalog-sync.py)
3. **Limited 商品联调及审核。** 用独立测试买家走允许的测试订阅，验证采购 A、部署 B、OCI 下载、两类节点拉取和真实许可。按支持团队确认的流程提交审核；记录完成状态和首发工件。
4. **正式首单。** 向客户发 Private Offer，交付负责人依据 Agreement 记录核对已成交。客户用同一版发布工件自助安装。双方验收真实业务与账单，交付负责人登记升级及支持交接。

### 5.2 验收表

| 验收项 | 通过标准 | 留存证据 |
| --- | --- | --- |
| **采购和账单** | A 能接受正式报价，卖家 Agreements 中可关联同一合同，买家付款账号的已出账记录与约定金额或分期计划吻合。 | Offer ID、Agreement ID、脱敏计费记录。首期发票未到约定开票日时标为待核对。 |
| **商品访问与许可** | B 获权后可见交付选项并下载 Chart。独立测试的未订阅账号拒绝下载同一私有工件。取得许可、明确失效、暂时无法核验与恢复的行为符合准入设计。 | Grant 状态、Chart 版本、下载结果、Control Plane 核验和准入记录。 |
| **干净 EKS 安装** | 客户按手册完成两段安装。普通节点和 Sandbox 节点均从空缓存拉取所需镜像，包含初始化 Job 与动态 Sandbox。 | Chart 版本、Helm revision、节点类型、镜像 `imageID` 和对应发布摘要。 |
| **真实业务** | 客户管理员经 HTTPS 登录，执行一个使用真实模型的 Agent 任务，确认 Sandbox 创建、任务成功且产物可读。启用 LightRAG 并完成文档索引和实际召回。 | 任务 ID、产物、索引与召回记录。 |
| **升级与恢复** | 使用两套固定版本演练升级，验证运行时目录及新建 Sandbox 镜像。按数据库迁移兼容性演练失败恢复，回查 PVC、历史任务、S3 对象和知识数据。 | 两个版本、对应摘要、恢复步骤和关键数据复查结果。 |

故障和恢复场景在与客户配置等价的独立环境演练。客户首单签收以订单、EKS 实装与真实业务证据为准，财务再按已出账记录确认计费。 [AWS 容器产品测试与发布](https://docs.aws.amazon.com/marketplace/latest/userguide/test-release-product.html) · [Knowledge 验收](../context-kg/technical/operations/embedding-runtime-delivery.md) · [Helm 升级与运行时同步](../deploy/helm/README.md)

## 6. 当前状态

仓库已具备现有 Release、AWS Helm 预设和 EKS 部署入口。本文中的 Marketplace 发布配置、角色凭据与合同模块、客户 values 模板均为实施方案。AWS 控制台路径依据官方文档核对，卖家账号权限、商品审核、实际买家跨账号拉取与首单交易仍待联调。
