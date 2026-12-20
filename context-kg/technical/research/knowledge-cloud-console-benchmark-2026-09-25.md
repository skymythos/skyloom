---
type: Technical Research
title: 五家云知识库控制台与质量评估能力对照
description: 基于阿里云百炼、腾讯云智能体开发平台、Amazon Bedrock、Google Agent Search 和 Azure AI Search 官方资料，提炼知识库控制台的信息架构、检索测试、质量评估与图谱边界。
tags: [knowledge, rag, console, evaluation, graph, primary-source]
status: draft
updated: 2026-09-25
sources:
  - id: aliyun-create
    resource: https://help.aliyun.com/zh/model-studio/rag-knowledge-base
    title: 阿里云百炼创建知识库
  - id: aliyun-docs
    resource: https://help.aliyun.com/zh/model-studio/rag/documents
    title: 阿里云百炼文档管理与解析
  - id: aliyun-retrieval
    resource: https://help.aliyun.com/zh/model-studio/rag-knowledge-retrieval
    title: 阿里云百炼知识检索
  - id: tencent-recall
    resource: https://cloud.tencent.com/document/product/1759/135538
    title: 腾讯云知识库召回测试
  - id: tencent-graph
    resource: https://cloud.tencent.com/document/product/1759/128202
    title: 腾讯云知识图谱 GraphRAG
  - id: aws-test
    resource: https://docs.aws.amazon.com/bedrock/latest/userguide/kb-test-retrieve.html
    title: Amazon Bedrock 知识库检索测试
  - id: aws-eval
    resource: https://docs.aws.amazon.com/bedrock/latest/userguide/knowledge-base-eval-llm-results.html
    title: Amazon Bedrock RAG 评估指标
  - id: aws-graph
    resource: https://docs.aws.amazon.com/bedrock/latest/userguide/knowledge-base-build-graphs-build.html
    title: Amazon Bedrock Knowledge Bases Neptune Analytics GraphRAG
  - id: google-preview
    resource: https://docs.cloud.google.com/generative-ai-app-builder/docs/preview-search-results
    title: Google Agent Search 搜索预览
  - id: google-eval
    resource: https://docs.cloud.google.com/generative-ai-app-builder/docs/evaluate-search-quality
    title: Google Agent Search 搜索质量评估
  - id: azure-portal
    resource: https://learn.microsoft.com/en-us/azure/search/get-started-portal-agentic-retrieval
    title: Azure 门户 Agentic Retrieval 入门
  - id: azure-rag-eval
    resource: https://learn.microsoft.com/en-us/azure/foundry/concepts/evaluation-evaluators/rag-evaluators
    title: Microsoft Foundry RAG evaluators
---

# 五家云知识库控制台与质量评估能力对照

## 范围与证据口径

截至 2026-09-25，本文只采用五家厂商的一手文档。下表的“官方现状”描述对应产品及其控制台/API；“借鉴”是对 Fusion 控制台的设计推导，不等于 Fusion 已实现。腾讯云资料对应**智能体开发平台**，Google 主要对应 **Agent Search**（不是把 Vertex AI RAG Engine 的功能混作同一个控制台），Microsoft 对应 **Azure AI Search Agentic Retrieval / Foundry IQ**。能力未在所列官方资料中确认时，只写“未据此确认”，不推断不存在。

| 厂商 | 官方现状与可借鉴点 | 能力边界与来源 |
| --- | --- | --- |
| 阿里云百炼 | ① “数据接入 → 知识管理 → 创建知识库”，创建时明确知识库类型、使用场景、解析/切片与向量设置；文档列表显示解析、切片、向量化进度。② 文档可进入切片列表，查看原文、元数据、标签，切片有启停与详情。③ 检索窗口展示命中切片、相似度、来源和耗时。借鉴“目录 → 单库文档与切片 → 检索测试”的渐进层级。 | 文档搜索、数据查询、图片问答、音视频搜索是不同库类型；不能把其全部配置平铺给普通文档库。官方这些页面未确认内建图谱控制台，也未确认带标注集的统一 RAG 评估报告。[创建知识库](https://help.aliyun.com/zh/model-studio/rag-knowledge-base)、[文档管理](https://help.aliyun.com/zh/model-studio/rag/documents)、[知识检索](https://help.aliyun.com/zh/model-studio/rag-knowledge-retrieval) |
| 腾讯云智能体开发平台 | ① 知识库菜单有独立“召回测试”，可选库、设检索/重排/阈值、看切片内容、相似度、来源、原文，并做最多三组配置对比；测试配置不写回应用。② “知识图谱”有明确的构建、查看、更新流程；左栏统计/类型筛选，中间网格图或三元组列表，右栏实体/边详情及源文档、切片。③ 导入/切分单独配置，切片大小会影响召回质量。借鉴“可反复试验的检索测试”与“图谱画布 + 列表 + 溯源”的分工。 | 召回测试有套餐和模型资源前提，最多十库、三组配置；图谱问答当前文档称只支持标准模式，且图谱构建/检索按单库，开启后可能增加耗时。图谱可视化是实体关系的管理视图，**不是**检索执行轨迹。[召回测试](https://cloud.tencent.com/document/product/1759/135538)、[切分设置](https://cloud.tencent.com/document/product/1759/122551)、[GraphRAG](https://cloud.tencent.com/document/product/1759/128202) |
| Amazon Bedrock Knowledge Bases | ① 知识库测试可从列表或单库页打开右侧测试面板，切换“仅检索/生成回答”；仅检索按相关性展示源切片，展开看原文、元数据和查询配置。② 数据源接入时设解析/切片；切片策略接入后不可直接修改。③ 另有 RAG evaluation job，分“仅检索”和“检索并生成”，报告卡区分上下文相关性/覆盖率与回答正确性、忠实性、引文等。借鉴测试与离线评估分层。 | 部分测试配置因 customer-managed/managed KB 不同而异；评估指标需要数据集与评估作业，不能把一次检索的相似度直接称为质量分。GraphRAG 构建能力见下文，未据此确认通用图谱画布。[测试](https://docs.aws.amazon.com/bedrock/latest/userguide/kb-test-retrieve.html)、[接入与切片](https://docs.aws.amazon.com/bedrock/latest/userguide/kb-data-source-customize-ingestion.html)、[评估类型](https://docs.aws.amazon.com/bedrock/latest/userguide/evaluation-kb.html)、[评估指标](https://docs.aws.amazon.com/bedrock/latest/userguide/knowledge-base-eval-llm-results.html) |
| Google Agent Search | ① 产品对象分 App 和 data store：控制台 Preview 输入查询，结果显示标题、摘要、URL，可按 data store 限定。② 创建非结构化 data store 时可选择解析/切片；针对 RAG，官方建议创建时开启文档切片。③ 搜索质量评估用 sample query set + 预期文档 URI/可选页码，提供 Recall、Precision、NDCG，能看汇总、逐查询和历史趋势。借鉴“文档级标注集 + 可比较的检索质量”以及预览中的可点开来源。 | 搜索质量评估文档标注 **Preview**，且不支持关联多个 data stores 的 App；它是 Agent Search 的搜索质量评估，不代表 Vertex AI RAG Engine 有同样控制台。所查文档未确认实体关系图谱画布。[预览](https://docs.cloud.google.com/generative-ai-app-builder/docs/preview-search-results)、[数据源](https://docs.cloud.google.com/generative-ai-app-builder/docs/create-data-store-es)、[解析切片](https://docs.cloud.google.com/generative-ai-app-builder/docs/parse-chunk-documents)、[质量评估](https://docs.cloud.google.com/generative-ai-app-builder/docs/evaluate-search-quality) |
| Azure AI Search / Foundry IQ | ① Azure 门户将 Knowledge sources 与 Knowledge bases 分成两个对象/入口；创建 Blob knowledge source 时自动生成 data source、skillset、index、indexer，KB 引用来源。② 门户 chat playground 返回引文和检索 debug activity；activity 可看规划、来源调用耗时、排序/回答等，references 可回到来源。③ Text Split 等可配置分片/重叠，索引器历史与 Debug sessions 用于解析/索引错误。借鉴“来源/索引健康”与“单次检索活动记录”的运维视角。 | 门户完整 agentic retrieval 仍为 Preview；Knowledge source 与 KB 是不同资源；Fabric Ontology 作为远程知识源可返回实体关系答案，不等于 Azure AI Search 自带通用图谱画布。[门户快速入门](https://learn.microsoft.com/en-us/azure/search/get-started-portal-agentic-retrieval)、[来源类型](https://learn.microsoft.com/en-us/azure/search/agentic-knowledge-source-overview)、[响应活动与引用](https://learn.microsoft.com/en-us/azure/search/agentic-retrieval-how-to-retrieve)、[分片](https://learn.microsoft.com/en-us/azure/search/vector-search-how-to-chunk-documents)、[索引调试](https://learn.microsoft.com/en-us/azure/search/cognitive-search-how-to-debug-skillset) |

**AWS 图谱能力补充。** Bedrock Knowledge Bases 的 GraphRAG 可选 Neptune Analytics 作为图与向量存储，接入 S3 文档后自动抽取实体、事实与关系，并由服务管理图的创建和维护。这确认了**图谱构建/检索能力**，但该官方页面没有证明知识库控制台提供可交互的实体关系画布；不能把腾讯云的图谱 UI 推给 AWS。[AWS 官方 GraphRAG 创建文档](https://docs.aws.amazon.com/bedrock/latest/userguide/knowledge-base-build-graphs-build.html)

**Azure 评估能力补充。** Microsoft Foundry 的 RAG evaluators 将过程评估（有相关性标注的 Document Retrieval，含 Fidelity、NDCG、XDCG 等；无标注时的 LLM Retrieval）与结果评估（Groundedness、Relevance、Response Completeness 等）区分开。Groundedness Pro 与 Response Completeness 在该文档标为 Preview。它们是 Foundry 评估能力，不应直接描述为 Azure AI Search 单库页现成的质量仪表盘。[Microsoft Foundry 官方 RAG evaluators](https://learn.microsoft.com/en-us/azure/foundry/concepts/evaluation-evaluators/rag-evaluators)

## 面向 Fusion 的设计推导（待本地能力核对）

1. **单库页保留稳定主层级**：概览、文档、检索测试、知识图谱、质量与使用、设置。文档导入/解析进度和切片详情属于“文档”；试验参数、来源切片、相似度和耗时属于“检索测试”。该划分参考百炼、腾讯云和 Bedrock，不主张照搬各家的资源模型。
2. **质量与使用分开解释**：导入成功率/失败数、切片覆盖、请求量和耗时是运行状态；Recall@K、Precision@K、NDCG、上下文相关性、回答忠实性等需要标注集或评估作业。没有基准问题集时，显示“尚未评估”，不要用单次相似度冒充整体质量。[Google 指标定义](https://docs.cloud.google.com/generative-ai-app-builder/docs/evaluate-search-quality)、[AWS 指标定义](https://docs.aws.amazon.com/bedrock/latest/userguide/knowledge-base-eval-llm-results.html)
3. **图谱与检索追踪是两个对象**：图谱页可用实体/关系类型筛选、画布/列表切换、节点详情和源切片溯源；检索测试页才展示本次查询的命中/来源/耗时和可能的执行活动。腾讯云的 GraphRAG 页和 Azure 的 activity/references 分别支撑这两种视图，不能互相替代。[腾讯云图谱](https://cloud.tencent.com/document/product/1759/128202)、[Azure 检索响应](https://learn.microsoft.com/en-us/azure/search/agentic-retrieval-how-to-retrieve)

## 未确认项

- 本文没有进入各家需登录的实际控制台；页面布局来自官方操作文档与其内嵌截图，实际控制台可能变化。
- 没有把厂商功能、指标或费用视为 Fusion 已有能力；本地 API、实体关系模型、可观测数据与测试集能力须由实现侧逐项核对。
