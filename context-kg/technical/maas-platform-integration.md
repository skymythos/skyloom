---
type: Integration Design
title: 可选 MaaS 部署、统一登录与成员凭据托管
description: 以 ai-gateway 独立制品、Skymythos OIDC 和公开管理 API 实现可选内置 MaaS、成员自动发钥及查询。
tags: [maas, ai-gateway, identity, oidc, openapi, provisioning]
status: draft
updated: 2026-11-12
sources:
  - id: oidc-provider
    resource: ../../components/control-plane/docs/oidc-provider.md
    title: 通用 OIDC Provider 配置与协议边界
  - id: deployment
    resource: ../../deploy/helm/maas.md
    title: 可选 MaaS 部署与升级
  - id: native-verification
    resource: ../../components/console/web/fixtures/maas-real-pages/integrated-README.md
    title: 两侧原生应用隔离验收入口
---

# 可选 MaaS 部署、统一登录与成员凭据托管

## 状态与范围

2026-11-10 已在两个仓库实现可选 MaaS 接入、OIDC 统一登录、受限管理 API、成员凭据对账、原生 Console 入口和独立部署制品。隔离环境的真实浏览器已验证管理员与普通成员链路；完整质量门禁与生产环境验收分开记录，本文仍为 draft，不表示已上线。

旧 ApiGo 账户登录、绑定、回调和配置已退役；ApiGo 模型网关、目录和价格解析继续保留。历史 migrations、用户数据与旧列保留，不按邮箱迁移身份或重置密码。Chart 拒绝旧 `apigoOIDC` values，部署方升级前须保证旧登录用户特别是管理员仍有可用登录方式。

供应商配置由部署方管理员在 ai-gateway 原生 Console 完成。普通成员各自维护供应商的 BYOK 隔离不在本次实现范围。

## 职责与凭据

- ai-gateway 独立负责供应商、模型、预算、API Key、用量和原生 Console，通过公开协议接入。
- Skymythos 负责人员身份、平台角色、成员生命周期及既有个人凭据的加密存储。推理使用现有模型协议直接访问 Gateway。
- OIDC 用于人员登录，独立 integration token 用于后台管理，成员个人 Key 用于个人模型调用，installation 专属项目 Key 用于平台模型调用。平台凭据不复用管理员个人 Key。
- Fusion 不复制 ai-gateway 业务源码或 SQL；上游独立发布镜像、Chart 和迁移制品，Fusion 只持有接入配置及自己的对账数据。

联合交付围绕两个项目的协议、独立版本、部署配置和业务验收协作。Fusion 集成任务统一记录两边的交付状态；Gateway 修改在其自身仓库维护，不能用跨仓库源码合并代替接入与联调。

## 供应商出口与可观测

只有 ai-gateway 可以直接连接模型供应商。Fusion 推理、MaaS 原生 Console 的普通及 Lyra Chat，以及供应商余额探测和模型目录读取都经过 Gateway。Chat 使用调用者合法持有的模型 Key；后台管理接口使用独立鉴权，不能复用成员 Key 绕过管理权限。Gateway 不可用时请求失败，不回退到供应商直连。

指定供应商是经鉴权的单次请求约束，贯穿 Gateway 的预留和重试；指定供应商失效时不能切到其他供应商。协议元数据可以由控制面读取，供应商出站请求由 Gateway 执行。

两个项目可以共享 GreptimeDB 实例，MaaS 使用独立数据库保存指标、应用日志和 trace。可观测接入由安装点配置协调，保留既有数据、PVC、Secret 和原 Fusion 采集配置。原生调用日志读取持久化用量记录；应用日志已入库不代表业务调用日志或结算已成功。

联合验收必须使用真实 Chat，关联同一请求的用户与 Key、Gateway 用量确认、单次结算、原生调用日志及平台到 Gateway 的 trace。Gateway 负责兼容供应商响应编码和真实请求 ID；不能把 Gateway 本地 ID 当作供应商 ID，也不能用未知用量补造账单。

## 统一登录

链路：`ai-gateway → Skymythos OIDC authorize → Skymythos Session 或登录页 → OIDC callback → ai-gateway 原生 Session`。

Skymythos 作为通用 OIDC Provider，使用成熟协议库，实现 discovery、authorize、token、JWKS、userinfo。支持 Authorization Code + PKCE S256，精确 redirect URI、state、nonce、issuer、audience、签名与过期校验。签名密钥和授权事务持久化；授权码一次消费。登录页只携带不透明恢复标识，并通过文档导航恢复授权事务。

飞书等上游登录先建立 Skymythos Session，再由同一 OIDC 出口登录 MaaS；MaaS 不需要飞书 token 或 client secret。真实飞书租户、浏览器扫码与外部登录回调尚未进行本次端到端验收，不能由密码登录成功推断其全部通过。

稳定身份为 `(issuer, sub)`，其中 sub 使用 Skymythos User ID。邮箱与姓名只作为可更新资料，不自动关联 MaaS 同邮箱本地账号。管理 API 与 OIDC 使用同一映射，先登录或先预创建都不会再创建第二个成员。只有平台 admin 映射为 MaaS admin，Workspace 角色不能提升实例权限。

`auth_time` 使用实际 Session 创建时间，不虚构密码认证 `amr`；`prompt=login` 和 `max_age` 要求更新会话，`prompt=none` 无会话返回 `login_required`。生产要求 HTTPS；本地 HTTP 需显式配置开关。SSO 不等于单点退出，已开始的模型流也不承诺即时终止。

配置、支持的 prompt 和密钥边界以 [OIDC Provider 文档](../../components/control-plane/docs/oidc-provider.md) 为准。

## 管理 OpenAPI

ai-gateway 使用独立 `X-Platform-Authorization` token，并绑定 installation 与受信 issuer。此 token 不复用全权限内部 listener token，不能进入浏览器、URL 或推理请求。部署 Secret 提供凭据；生产通过 HTTPS 传输。

| 接口 | 已实现行为 |
| --- | --- |
| `GET /api/v1/integrations/capabilities` | 返回版本与支持能力。 |
| `POST /api/v1/integrations/members/ensure` | 按稳定外部身份幂等创建或更新姓名、邮箱、平台角色与 active/suspended 状态。 |
| `GET /api/v1/integrations/members?external_id=...` | 查询本 installation 管理的成员。 |
| `POST /api/v1/integrations/credentials/ensure` | 受限恢复交付成员默认个人 Key，返回字符串 key_id、api_key 和 int64 generation。 |
| `POST /api/v1/integrations/platform-credential/ensure` | 幂等准备 installation 独占项目和项目 Key。 |

新接口使用真实 HTTP 403、422、503 表达权限、输入及同步失败。空库只允许受信平台 admin 初始化；外部托管身份没有随机本地密码。并发 ensure、响应丢失或 Fusion 本地回执失败不引起 Key 轮换。人工删除的默认 Key 不由 ensure 隐式重建，人工预停用的 Key 不由恢复同步静默启用。

预算、用量查询、显式轮换、独立撤销操作及完整 SCIM 不属于本次新增合同；不能因 ai-gateway 原生具有相关业务，就声称集成 token 已获得这些能力。integration token 更换使用部署 Secret 更新，不承诺双 token 过渡期。

## 自动分配与一致性

Fusion 在 PostgreSQL 持久化部署选择、账号同步回执与分布式锁，每 5 秒按当前平台账号事实对账，覆盖 active、suspended、deleted 人类账号。未选择或部署禁用时不访问远端。加入第二个 Workspace 不重复开户，退出 Workspace 不当作平台账号停用。

个人 Key 复用已有加密存储和 CAS；人工凭据替换、删除或网关端点变化时报告冲突，不静默覆盖。凭据加密绑定预期端点，避免并发修改地址时泄露。远端成功但本地回执失败可重试认领同一 Key。generation 使用 Go int64 与 PG bigint，升级保留已有回执数据。

PG 成员状态更新后，MaaS 撤销原生 access/refresh Session，并同步 Redis Key 投影。Redis 同步失败返回 503，Fusion 保留失败并继续对账。失败期间 Gateway 的旧缓存可能继续接受新请求；不承诺固定撤销时限，也不以 L1 缓存时间代替端到端保证。恢复后原个人 Key 可重新使用，已撤销会话不会恢复。

## 模型目录与原生页面

ai-gateway `/v1/models` 返回 `catalog_version: ai-gateway.v1`。Fusion 对该显式版本解析协议、容量和价格扩展，不依赖公网域名；缺失或未知版本按 ID-only 处理。既有 ApiGo 识别继续兼容。版本标记不证明签名、推理健康或模型调用成功。

部署已允许接入时，管理员在首次配置选择内置 MaaS，再打开 ai-gateway 原生控制台配置供应商与模型，返回 Fusion 读取目录并明确勾选保存。选择、平台凭据就绪与模型可推理分开显示。成员无需填写 URL/Key；状态页提供就绪、处理中、失败重试和人工凭据冲突提示。

ai-gateway 目录只投影可用供应商模型，供应商余额为 0 时目录为空。本地验收通过原生充值表单增加隔离测试账本余额，不代表真实资金支付。

## 部署与升级

默认关闭 MaaS 和 OIDC Provider。Fusion Chart 引用外部服务地址和 Secret，校验 HTTPS、issuer 一致性及必需凭据；上游 Chart 独立部署 CP、Gateway/Engine，保留独立 PG/Redis 和既有 PVC。当前 Gateway 同步等待用量回报确认，没有可在进程重启后恢复未上报请求的持久化 outbox；回报失败须按实际证据对账。迁移镜像显式选择 initialize/upgrade，advisory lock 串行化，升级事务只执行上游增量制品。拒绝空库升级或非空库初始化。

真实隔离 PG 已验证初始化、重复升级、旧管理员、个人 Key 密文及平台设置保留，且本地 creator 保护和 managed 同步例外有效。2026-11-12 的 OrbStack 联调已验证目标安装点的 Kubernetes 滚动升级、HTTPS 入口及既有 PVC、Secret 和业务记录保留；未部署生产或现有 minikube。运维入口见 [可选 MaaS 部署](../../deploy/helm/maas.md)。

## 验证证据与边界

真实浏览器使用两边 production build、真实会话和 HTTP 请求，没有拦截业务响应、注入假 token 或跳过初始化门禁。1024、1440、1920 三档共 33 张截图，断言无横向溢出并记录 computed style。脚本和执行方式见 [原生联调说明](../../components/console/web/fixtures/maas-real-pages/integrated-README.md)。

已验证管理员 SSO、原生供应商/模型保存刷新、Fusion 目录发现与启用、个人加密凭据准备、普通成员首次登录授权恢复、独立个人 Key、重复 ensure 不轮换，以及账号停用/恢复传播到真实 Rust Gateway。成员由真实管理 API 创建，此步骤不冒充成员管理页面验收；本次成功报告从已有初始化账号继续，首次初始化截图属于此前独立执行。

协议与真实 PG 回归覆盖 PKCE/state/nonce、redirect/code 重放、签名、prompt/max_age、并发、响应丢失、本地回执失败、跨副本锁、人工替换冲突、端点变化、Redis 失败重试与 generation 升级。

2026-11-12 的 OrbStack 联调已验证真实供应商 Chat 完整返回、原生调用日志、用户与 Key 归属、一次用量与结算，以及共享 GreptimeDB 中平台到 Gateway 的父子 trace。较早一笔验收请求因用量报告未获确认，已保留预留并标记待对账；完整原始用量缺失时不补造结算。

真实飞书租户、完整 Embedding/Sandbox 初始化、生产部署和生产升级仍未验证。完整门禁结果以对应交付回执为准，不能用专项测试或浏览器通过代替。

## 参考

- [企业身份与文档连接器边界](adr/enterprise-identity-document-connectors.md)
- [ApiGo 模型目录能力识别](adr/apigo-model-discovery.md)
- [OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html)
- [SCIM Core Schema](https://www.rfc-editor.org/rfc/rfc7643)
