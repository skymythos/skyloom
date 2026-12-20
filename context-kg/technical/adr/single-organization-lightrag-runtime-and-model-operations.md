---
type: ADR
title: 单 Organization 的 LightRAG 数据面与模型运维
description: 固定一个 Organization 一个 LightRAG 实例、每知识库独立 Namespace、实时授权和 AI Gateway 模型边界。
tags: [knowledge, lightrag, organization, authorization, ai-gateway]
status: stable
updated: 2026-09-11
---

# 单 Organization 的 LightRAG 数据面与模型运维

## 决策

每个 Fusion Organization 只绑定一个 LightRAG 实例。LightRAG 不保存 Fusion 用户、密码、Membership、Grant 或产品角色；它只接收来自 Control Plane 的短时、可防重放的服务断言，并在独立 Namespace 内完成解析、Embedding、索引和检索。

每个 Knowledge Base 对应一个严格 Namespace：`kb_<knowledge_base_uuid_without_hyphens>`。Namespace 不按 Workspace 或用户复用，LightRAG 也不提供跨 Namespace 的产品授权判断。Fusion 是 Knowledge Base、Owner、Scope、Grant、审计和 Recall Evidence 的唯一权威。

Scope 固定为：

- `self`：仅 Owner Subject 可读。
- `workspace`：Owner Workspace 成员可读，也可显式授权给同 Organization 的其他 Workspace。
- `public`：仅同 Organization 的已登录成员可读；不提供匿名访问，也不允许跨 Organization。

每次 Recall 都实时重新计算 Principal、Organization、Workspace Membership、Scope 和 Grant。Task 只绑定 Knowledge Base 与最小 Recall Token，不冻结知识库快照或文档版本；撤销 Grant 后下一次 Recall 必须立即拒绝。每次成功或拒绝都保存脱敏 Recall Evidence。

## Knowledge 图谱读取与页面分层

用户确认 `output/knowledge-demo.html` 作为本次 Knowledge 目录与图谱交互的参考。生产目录统一显示可访问知识库，归属和可见范围作为资源字段；创建与内容检索在各自弹窗内完成，不能同时占据资源列表。知识库详情保留文档工作台，增加只读图谱视图和来源面板。Demo 的内容、实体数、关系和布局坐标仅为样例，不能成为生产数据或领域规则。

图谱是当前单库知识关系的派生读取视图，不拥有新的授权或编辑权。请求链路为 Console → Control Plane `knowledgeBase.graph` → LightRAG `/internal/fusion/v1/graph`，沿用当前 Principal 和目标库的 Scope/Grant，每次重新检查访问权。浏览器只提供 Knowledge Base ID 和有界搜索条件，Namespace 与服务凭据由后端解析；LightRAG 的 Namespace 断言同时绑定请求方法、路径和正文。

实体、关系和合并描述必须有可证明的来源：数据面将 `source_id` 解析到同 Namespace 的 chunk，并匹配当前 ready 文档版本的 build ID 与对象 Key；Control Plane 再核对来源是否属于该库当前已发布 revision。任何来源失效时整项过滤，不能只删除来源列表后保留混合描述；删除端点后同时过滤悬空关系。来源返回文档/版本/chunk 标识和引用内容，不返回对象存储 Key 或服务凭据。来源点击打开对应发布版本，不能隐式跳到管理员当前草稿。

一次读取最多 200 个节点、2000 条关系；每项最多 16 个完整有效来源、单份引用最多 16KiB，数据面完整 JSON 响应预算 6MiB，展开深度 1–3；候选与 chunk 读取均分批限界。后端限制和来源过滤导致的未完整展示均明确反馈，不以缩小字号或无限加载展示全图。空图、没有匹配、接口未支持、读取失败和无权限保持独立状态。发布/归档后失效图谱缓存，重新查询；失败或撤权时不保留旧来源面板。

## 模型与凭据

平台模型目录由 Fusion 的 AI Gateway 统一管理，类型为 Chat、Embedding、Rerank 和 VLM。Knowledge 当前只接收文本、PDF 和图片；音频与视频在服务端拒绝。

Embedding 从 Gateway 发现到 Platform Knowledge 配置、LightRAG 调用均使用 Provider 返回的原始 Model ID，不生成逻辑别名，也不在 Control Plane 固定某个模型名称或维度。Control Plane 通过一次真实 `/v1/embeddings` 响应检测并保存输出维度；模型或维度变化时必须重建对应向量索引。Workspace 专属 Gateway Key 优先；未设置时继承配置 Gateway 时保存的 Platform Default Key。专属 Key 已配置但失效时失败关闭，不静默回退，以免污染成本归属。

LightRAG 只获得当前请求所需的解析后模型调用信息，不能成为第二套模型配置权威。成本事件必须包含 Organization、Workspace、用途、模型、凭据来源与请求 ID。

## 文本抽取的模型配置衔接

LightRAG 文本抽取通过专用内部 `POST /internal/lightrag/v1/chat/completions` 调用 Control Plane。固定别名 `fusion-knowledge` 只标识服务用途，实际 Gateway、Provider Model ID 和当前平台凭据在每次请求时由 `ResolvePlatformAgentModel` 解析。平台页面调整 Gateway 地址、默认模型或凭据 revision 后，新请求使用最新配置；进行中的请求保持已解析参数，不自动跨模型或协议重试。

该入口只接受已声明支持 OpenAI Chat Completions 的平台默认模型；默认协议是 Responses 或 Messages 并不代表支持 Chat Completions。能力不兼容时明确拒绝，管理员需在既有模型能力配置中选择兼容模型。LightRAG 不再保存 LLM 上游地址、模型或平台 Key，Kubernetes 中的旧字段仅保留用于回滚，工作负载不再读取。

内部入口在独立监听端口和 ClusterIP Service 上提供，NetworkPolicy 仅允许 LightRAG Pod 访问；调用还需专用的服务 token。服务 token 与上游平台 Key、Control Plane 到 LightRAG 的数据面 API Key、Namespace assertion 均保持独立。请求不能指定任意上游地址、凭据或模型；错误响应不暴露上游原始内容。部署先完成 Control Plane 启动，再切换 LightRAG，避免任务在入口未就绪时失败。

此次衔接针对文本抽取 LLM；Embedding 和 VLM 仍保持各自配置及能力边界，不能据此宣称图片处理或向量索引迁移已经完成。此服务当前只使用平台凭据，不读取用户或 Workspace 私有凭据。日志记录请求 ID 和解析出的模型/配置 revision；单库成本事件的完整归属仍需单独验证。

## 文档索引恢复与可视化状态

发布版本与索引尝试是不同身份。恢复操作针对当前最新已提交的发布版本：优先 pending，其次最新失败发布，最后当前已发布版本；不包含未提交的草稿。Control Plane 用 expectedRevisionId 校验用户看到的目标并重新校验管理权限。重试与重新同步均不创建发布版本、不修改源对象和正文，只创建新的 build_id；重复的进行中请求复用同一尝试。首次发布失败的文章也必须可恢复。

LightRAG Fusion Namespace 实例显式启用文档身份模式：提供 build ID 时保留完整源对象 Key，不以 basename 或相同正文跨文档/版本去重。同 build ID 仍幂等，chunk ID 必须以文档 build 为范围；正文与向量输入不加入用于绕过去重的伪内容。原生上传路径未显式启用时继续使用上游合同。

恢复受 Namespace 串行执行和 PostgreSQL 会话锁保护，排队状态先持久化；进程重启后重新驱动待处理版本。后台状态更新携带 build ID，旧尝试不能覆盖新尝试。已有可用 build 通过 serving_build_id 保留到新尝试完成，然后切换来源并清理旧索引；新发布版本成功之前，旧发布版本仍可检索。

同步完成必须同时满足 LightRAG doc_status=processed 与分块 full_doc_id 归属一致；ainsert 返回或 HTTP 202 只代表已接收/驱动处理。状态接口输出核对版本、核对时间及安全失败类别，不回传上游原始错误或凭据。检索与图谱以当前 serving build 和源对象 Key 双重核对，不能将同源对象旧重试结果归到新尝试。

Console 单独呈现发布和索引状态；未改草稿不以发布按钮重跑索引。管理者可重试失败/待确认索引，或重新同步当前完成版本；进行中禁重复。库级恢复只选择失败/待确认的当前已提交版本，受控提交并分别统计已接受、提交失败及真实索引状态，不将批量请求成功显示为全部索引完成。

图谱采用当前 serving 分块作为可见性证据。LightRAG 的共享图可能合并失败或尚未 serving 的尝试来源：有当前来源的实体/边保留存在性与当前来源，但混合的描述、类型、关键词和权重不作为当前版本信息返回；没有当前来源的项仍排除，并标记结果信息不完整。该保守投影不等同于每个版本独立图存储。

## 本地 Embedding 长文边界

本地 BGE-M3/llama.cpp 非因果编码不能把单篇输入拆到多个物理 micro-batch。运行时显式使用 8192 的 context、logical batch 与 physical batch，并以单槽处理限制并发注意力内存。真实 838 token 分块在默认 512 physical batch 下返回 500；提高 batch 后，原 3Gi 限制在 4902 token 长文验证中触发 OOM，因此本地限制调整为 8Gi。6300 字符、4902 token 的长文批量请求已返回两个有效的 1024 维向量，运行日志确认 `truncated=0`。短字符串探针不能替代长文与实际分块验证。

## 数据与部署

LightRAG 使用独立 PostgreSQL role、DSN 与 schema，方便独立部署和扩缩容；原始文本、PDF 和图片存入 S3/MinIO。Control Plane 只向 LightRAG 传递对象 Key、SHA-256 和 Content-Type，不传内联原文或任意 URL。

原生 LightRAG WebUI 仅是网络隔离的 break-glass 运维入口，不出现在 Fusion 产品导航中，不复用浏览器用户会话。正式产品操作全部经 Fusion Console 与 Control Plane。

## 后果

- Organization Runtime 配置只包含实例 Base URL 和内部 API Key，不再出现 Workspace 数据面连接或用户映射。
- Knowledge Base 创建时同步建立 Namespace；删除时只清理该 Namespace。
- LightRAG 故障不会绕过 Fusion 授权，授权故障一律失败关闭。
- 图片端到端能力只有在 VLM 与 Embedding 均配置并验证后才能声明可用。
- 模型或维度变化需要显式迁移和重建索引，不能原地漂移。

## 证据

- `components/control-plane/internal/knowledge/service.go`
- `components/control-plane/internal/knowledge/task_access.go`
- `components/control-plane/internal/knowledge/lightrag.go`
- `components/control-plane/internal/knowledge/graph.go`
- `components/control-plane/internal/knowledge/graph_test.go`
- `components/control-plane/deploy/local/lightrag/`
- `deploy/helm/fusion-harness/templates/lightrag.yaml`
