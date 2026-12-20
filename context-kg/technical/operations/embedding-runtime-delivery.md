---
type: Operations Runbook
title: LightRAG 与 BGE-M3 交付验收
description: 说明本地及企业交付中的 PostgreSQL、对象存储、AI Gateway 与分层验收边界。
tags: [embedding, knowledge, lightrag, kubernetes, delivery, gpu]
status: stable
updated: 2026-11-15
---

# LightRAG 与 BGE-M3 交付验收

> 本文保留 Knowledge 与 Embedding 的长期运行、备份和验收合同。旧 `deploy/kubernetes` 安装路径已退役；当前部署操作以 [Kubernetes Helm 三环境部署](/technical/adr/kubernetes-helm-environments.md)、[Helm 部署说明](../../../deploy/helm/README.md) 和[业务组件部署说明](../../../deploy/helm/components/README.md)为准。

## 交付组成

一个 Organization 部署一个 LightRAG 实例。实例使用独立 PostgreSQL role、DSN 和 schema；原始文本、PDF 和图片进入 S3/MinIO；LLM、Embedding 与 VLM 通过 AI Gateway 调用。平台按 Embedding Gateway 返回的原始 Model ID 调用模型，并从真实 Embedding 响应检测输出维度。本地示例交付仍预装 `BAAI/bge-m3`，其验收维度为 1024，但这不是 Control Plane 对模型名称或维度的硬编码限制。

本地 OrbStack 由 Helm 私密 values 创建所需 Secret，并用 Chart 的 `lightrag.enabled`、`embedding.enabled` 显式安装数据面。LightRAG 仅暴露 ClusterIP；原生 WebUI 不建立产品域名，只用于受限网络内的 break-glass 诊断。

必需配置：

- `FUSION_LIGHTRAG_ORG_ID`：唯一 Organization ID。
- `FUSION_LIGHTRAG_BASE_URL` 与内部 API Key。
- 独立 PostgreSQL DSN/schema。
- `FUSION_KNOWLEDGE_S3_ENDPOINT`、Bucket、Region 与对象存储凭据。
- AI Gateway 的 LLM、Embedding、VLM Base URL 和 Platform Default Key。

Embedding 的连接、模型与凭据统一由平台管理，Workspace 不提供独立 Key 或模型选择。新知识库使用平台配置，数据访问仍按知识库及 Workspace 权限校验；历史索引保持原模型与维度绑定，旧 Workspace 凭据仅保留内部读取兼容，不再提供配置入口。配置归属与变更边界见 [Embedding 由平台统一管理](../adr/platform-managed-embedding.md)。

普通 LLM 的 Workspace 凭据遵循其原有合同；这不为 Workspace 增加 Embedding 配置能力。

## 摄取合同

Fusion 只允许手写 Markdown、`.txt`、`.md`、`.pdf`、`.png`、`.jpg/.jpeg` 和 `.webp`。浏览器 accept 只是提示，服务端白名单才是权威。音频、视频、任意网页 URL 和不在白名单内的格式都拒绝。

Control Plane 先将原始内容写入对象存储，再仅把 Object Key、SHA-256 与 Content-Type 交给 LightRAG。LightRAG 必须复核摘要，且只能访问配置 Bucket；禁止接受任意文件路径、任意 URL 或内联大正文。

## 分层验收

1. 基础设施：镜像以 digest 固定，Pod Ready，PostgreSQL 和对象存储连通，健康端点成功。
2. 数据面合同：有效服务断言可建立 canonical Namespace；断言重放返回冲突；错误 Organization、Namespace、正文摘要或媒体类型被拒绝。
3. 模型合同：Gateway 发现的原始 Model ID 与实际调用完全一致，返回非空且全部有限的向量；本地 `BAAI/bge-m3` 基线应返回 1024 维，图片链路还需验证 VLM。
4. 业务 E2E：登录 Fusion，创建 Knowledge Base，摄取文本/PDF/图片，等待索引，查询命中并保存 Recall Evidence。
5. 授权 E2E：验证 self、Workspace、同 Org public；撤销显式 Grant 后下一次 Recall 立即拒绝。匿名与跨 Org public 始终拒绝。

Pod 健康不能替代模型调用，直接 LightRAG smoke 不能替代 Fusion 登录态业务 E2E，单元测试也不能替代运行中镜像和数据库边界验证。

## Minikube NVIDIA GPU 安装点

2026-11-15，`minikube-ubuntu` / `fusion` 的 Embedding 切换至 RTX 4060 Ti（8GB 显存）。保留原 `BAAI/bge-m3` Q8_0 GGUF、1024 维、模型 PVC、API Key、Service 与已有索引。Helm 可选参数见[组件配置参考](../../../deploy/helm/components/README.md#embedding)。

宿主机 Docker 的 GPU 支持之外，还须核对 Minikube 节点中的驱动库与 containerd。当前节点从宿主机同步相同版本的 NVIDIA 驱动文件，使用 NVIDIA Container Toolkit 配置独立 `nvidia` runtime，并保留默认 `runc`；安装官方 NVIDIA Device Plugin `0.20.1`，节点登记 `nvidia.com/gpu: 1`。驱动同步、containerd 原配置及 Helm 回退材料保存在安装点私密 state 目录。宿主机升级 NVIDIA 驱动或重建节点后，须重新核对节点驱动库与宿主版本，不能直接沿用旧快照。

安装点覆盖如下；其余原有配置继续复用，不能用本段替换完整 values：

```yaml
embedding:
  image: ghcr.io/ggml-org/llama.cpp@sha256:23708c067a3e528b5c3a748a2dc59766b5f6fc4cbc3c9a5e2df7ec8d261cf026
  imagePullPolicy: IfNotPresent
  runtimeClassName: nvidia
  extraArgs: ["--flash-attn", "off"]
  resources:
    requests: {cpu: 250m, memory: 768Mi, nvidia.com/gpu: 1}
    limits: {cpu: "4", memory: 16Gi, nvidia.com/gpu: 1}
```

此 CUDA 12.8.1 镜像对应上游 `server-cuda12-b10615`。原 CPU 引擎为 b10621；[六个提交的比较](https://github.com/ggml-org/llama.cpp/compare/b10615...b10621)未触及 CUDA、BGE 或 Embedding 推理路径，但切换仍须用原输入实测向量，不以版本接近替代兼容验收。上游同 b10621 未提供 Linux CUDA 镜像或 release tar，本安装点使用上述经验证的不可变镜像。

本安装点关闭 Flash Attention 后，四个中英及长文样本相对 CPU 的余弦相似度均高于 0.999；默认自动模式下，其中长文约为 0.9955，因此保留显式参数。两种模式差异的内部精确计算路径未审计，此结果不是所有模型或设备的统一精度阈值。GPU 切换验收时，`ctx-size`、`batch-size`、`ubatch-size` 均为 8192，`pooling=cls`、`parallel=1` 不变。临时 GPU Pod 的近上下文边界输入触及原 8Gi 进程内存上限；调整到 16Gi 后，8150 token / 10476 字符的请求返回 1024 维有限向量。此处 16Gi 是进程内存上限，显卡仍为 8GB。

同日后续按用户要求，将当前安装点的 `embedding.maxInputTokens` 持久设为 2048，统一三个 llama 参数及 LightRAG 的 `EMBEDDING_TOKEN_LIMIT`，继续使用 16Gi 内存上限、原模型及已有索引。配置经 Helm revision 80 部署；2048 token 输入返回 1024 维有限向量，10 条各 300 token 的批次正常逐条处理，中英短文本向量与调整前的余弦相似度均为 1.0。LightRAG 实际客户端及带 `--max-input-tokens 2048` 的基础合同脚本通过。当前引擎对 2049 token 输入返回 HTTP 500，错误明确为输入超过 2048 的物理 batch；调用方须在上限内分块，不能将此响应当作服务接受长输入或静默截断。LightRAG 与 BGE 的分词器不同，配置的 token 上限不能代替真实模型分词边界验证。上述检查未创建 Knowledge 测试数据，也未执行完整摄取与 Recall 业务 E2E。

验收先使用独立标签的临时 GPU Pod，不能复用正式 Service 的 selector 标签；调用成功后释放测试 Pod 的 GPU，再执行 Helm 切换。`embedding` 为 Recreate，且 LightRAG 的 Embedding 配置 checksum 会触发滚动重启，需预留短暂切换时间。当前配置持久保存在仓库外的 `~/.config/fusion/minikube-ubuntu/site.private.json` 与 `component-images.json`。

通过 `ctr` 导入 OCI 后，还须实际创建容器，不能只看 image list。当前 containerd 2.3 的 transfer 导入曾留下已删除的临时索引/manifest 名称，导致 CRI 报 `failed to check if this is a checkpoint image`。处理时核对真实内容摘要、CRI 引用与 containerd 名称，保留对应索引并登记同摘要的子 manifest 别名；不要删除集群或重复下载全部 layer 来掩盖引用问题。

GPU 验收至少包括 CUDA 设备发现、`llama-server` 的实际显存占用、上述原始模型合同脚本及 LightRAG 自身客户端调用。Pod Ready、`--list-devices` 或显存占用分别不能替代真实向量返回；完整登录态索引与 Recall 的业务验收仍按上文分层执行。

## 备份与恢复

Knowledge 恢复点必须同时包含同一窗口的 PostgreSQL `lightrag` schema 逻辑备份与 Knowledge Bucket 对象版本/清单；只恢复其中一侧会留下不可解析的版本或无来源的索引。恢复到空数据库时，先安装与源环境兼容的 `vector` 扩展（扩展位于 `public` schema，不包含在 `--schema=lightrag` 的 dump 中），再恢复 `lightrag` schema，最后按清单校验对象 Key、大小与 SHA-256。恢复演练至少核对文档版本、Chunk、Entity/Relation/Chunk Vector 数量，并通过 Fusion 登录态 Recall 复查 evidence；禁止把“dump 文件存在”当作可恢复证明。

生产恢复先进入隔离数据库和隔离 Bucket，验证通过后再切换受管运行时绑定。不得直接覆盖在线 schema、重建 Platform/Workspace Key 或用空索引启动后宣称恢复成功。

## 企业交付

企业离线包应包含固定 digest 的 LightRAG 镜像、BGE-M3 推理镜像/权重及其许可证、SBOM 和 SHA-256 清单。生产网络使用 ClusterIP、NetworkPolicy 和企业 Gateway 域名，不依赖 NodePort、`127.0.0.1` 或 `host.docker.internal`。数据库、对象存储和 Gateway 凭据由独立 Secret 管理，禁止写入 Git、日志或 Console 响应。
