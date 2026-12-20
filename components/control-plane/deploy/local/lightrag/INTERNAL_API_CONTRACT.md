# Fusion LightRAG internal API contract v1

Base path: `/internal/fusion/v1`. This prefix must be implemented by the
Fusion LightRAG fork and must not be registered as an authentication whitelist
path.

Every endpoint except `GET /health` requires both `X-API-Key` and a compact
HS256 JWS in `X-Fusion-Namespace-Assertion`. The JWS is signed by Fusion with
`FUSION_NAMESPACE_ASSERTION_KEY`; the fork rejects any missing, expired,
replayed or unverifiable assertion before selecting storage.

Required JWS claims:

```json
{
  "iss": "fusion",
  "aud": "lightrag-internal",
  "org_id": "org_123",
  "namespace": "kb_550e8400e29b41d4a716446655440000",
  "knowledge_base_id": "550e8400e29b41d4a716446655440000",
  "scope": "workspace",
  "owner_id": "usr_123",
  "workspace_id": "ws_123",
  "request_id": "uuid",
  "exp": 1760000000,
  "method": "POST",
  "path": "/internal/fusion/v1/documents/doc_123/versions",
  "body_sha256": "lowercase hex sha256 of the exact request body"
}
```

`org_id` must equal the instance `FUSION_ORG_ID`. A namespace is one Knowledge
Base authorization unit, always `kb_<knowledge-base-id>`, after canonical
identifier validation. `knowledge_base_id` is a UUID normalized by removing
all hyphens before signing, so the only accepted shape is
`kb_<32-lowercase-hex-uuid>` (for example
`kb_550e8400e29b41d4a716446655440000`). The assertion binds its `self`, `workspace` or `public`
scope and associated owner/workspace metadata to that one KB. It creates
request-local LightRAG storage contexts; it never uses a process-wide
`WORKSPACE` fallback for these paths. Fusion alone fans out only the currently
authorized KB namespaces, then merges and reranks evidence.
`GET` and `DELETE` bind `body_sha256` to the SHA-256 of an empty body. The
signed `path` is the URL path only; query parameters are intentionally excluded
and must not carry authorization-bearing inputs.

## Namespace and document lifecycle

### Ensure namespace

`PUT /internal/fusion/v1/namespaces/{namespace}` — idempotent. The endpoint
must use the same canonical `kb_<32-lowercase-hex>` namespace in the JWS.

```json
{"knowledge_base_id":"550e8400e29b41d4a716446655440000","scope":"workspace","owner_id":"usr_123","workspace_id":"ws_123"}
```

```json
{"namespace":"kb_550e8400e29b41d4a716446655440000","status":"ready"}
```

### Start a document version build

`POST /internal/fusion/v1/documents/{document_id}/versions`

```json
{
  "version_id":"ver_123",
  "source":{"object_key":"org/org_123/knowledge/doc_123/ver_123/source.pdf","sha256":"lowercase hex","content_type":"application/pdf"},
  "previousVersionID":"ver_122"
}
```

```json
{"document_id":"doc_123","version_id":"ver_123","build_id":"doc-doc_123-ver_123","state":"ready","updated_at":1760000000}
```

The fork reads the object itself from the configured private S3/MinIO bucket,
requires its SHA-256 to match, and accepts only txt, Markdown, PDF, PNG, JPEG,
and WebP. Images use the configured VLM role; audio/video and `inline_base64`
are rejected. `object_key` must be under `org/<asserted-org-id>/knowledge/`.

The fork writes only the candidate version. `previousVersionID` being absent or
`null` means there is no current ready pointer (first version or a document
without a published version); it never deletes a historical version. It must
not replace a ready version until the build reaches `ready`; Fusion performs
the control-plane atomic ready-pointer update after observing that state.

### List document versions

`GET /internal/fusion/v1/documents?limit=50&cursor=...&state=ready`

```json
{"items":[{"document_id":"doc_123","version_id":"ver_123","state":"ready","build_id":"build_123","updated_at":"2026-08-28T00:00:00Z"}],"next_cursor":null}
```

### Get build status

`GET /internal/fusion/v1/documents/{document_id}/versions/{version_id}/build`

```json
{"document_id":"doc_123","version_id":"ver_123","build_id":"build_123","state":"ready","phase":"indexed","error":null,"updated_at":"2026-08-28T00:00:00Z"}
```

The current fork performs this request synchronously and reports `indexing`,
`ready`, `failed`, or `deleted`. `failed` includes only a sanitized error code;
it never exposes a raw provider exception or credential. A future queued
implementation must preserve this endpoint and state vocabulary.

### Get current document content

`GET /internal/fusion/v1/documents/{document_id}/content` returns the latest
ready version's title, source metadata and extracted content. This content is
stored in `lightrag.fusion_document_versions` with the version state, so it is
available after a LightRAG process restart; it is never reconstructed from an
untrusted caller payload.

### Query

`POST /internal/fusion/v1/query`

```json
{"query":"how is data retained?","mode":"hybrid","top_k":20,"include_evidence":true}
```

```json
{"evidence":[{"document_id":"doc_123","version_id":"ver_123","chunk_id":"chunk_1","score":0.91,"content":"...","metadata":{"source_object_key":"..."}}]}
```

The endpoint must return retrieval evidence only; answer generation stays in
the caller. The adapter merges authorized namespace results, deduplicates and
reranks them before handing evidence to Tasks or the product API.

### 读取知识图谱

`POST /internal/fusion/v1/graph`

图查询参数必须放在 JSON body 内，因此 JWS 的 `body_sha256` 会绑定完整查询；
URL query string 不承载图查询或授权输入。

```json
{"label":"*","max_depth":2,"max_nodes":100}
```

- `label` 默认 `*`，最长 256 个字符；该值是 LightRAG 实体名，不是实体类型。
- `max_depth` 默认 `2`，只接受 `1..3`。
- `max_nodes` 默认 `100`，只接受 `1..200`。
- 未声明字段会以 `422` 拒绝。

成功响应只使用 snake_case，并且不返回 LightRAG 的原始 properties 或对象存储
key：

```json
{
  "nodes": [{
    "id": "844424930131969",
    "label": "Fusion",
    "entity_type": "organization",
    "description": "...",
    "sources": [{
      "document_id": "doc_123",
      "version_id": "ver_123",
      "chunk_id": "chunk-abc",
      "content": "..."
    }]
  }],
  "edges": [{
    "id": "1125899906842625",
    "source": "844424930131969",
    "target": "844424930131970",
    "label": "depends on",
    "description": "...",
    "weight": 1.0,
    "sources": [{
      "document_id": "doc_123",
      "version_id": "ver_123",
      "chunk_id": "chunk-abc",
      "content": "..."
    }]
  }],
  "is_truncated": false
}
```

锁定的 LightRAG `v1.5.6` 返回
`KnowledgeGraphNode{id,labels,properties}` 与
`KnowledgeGraphEdge{id,type,source,target,properties}`。其中实体名位于
`labels[0]`，实体类型位于 `properties.entity_type`，节点和关系的来源位于
`properties.source_id`，由 `<SEP>` 分隔真实 chunk ID。Fusion fork 不调用原生
未隔离 `/graphs` 路由，而是使用断言选出的 per-namespace LightRAG 实例，并通过
该实例的 `text_chunks.get_by_ids()` 反查每个来源。

每个节点或关系必须满足以下完整证明后才可返回：

1. 声明的全部 source ID 均存在，不允许只保留其中一部分；每项最多 16 个来源。
2. 每个 chunk 的 `full_doc_id` 必须精确等于当前 namespace 的 ready 元数据
   `build_id`，`file_path` 必须同时精确等于该行的私有 `source_object_key`。
3. LightRAG `properties.truncate` 必须为空。该字段非空表示 LightRAG 已裁剪
   provenance，而合并 description 可能包含未列出的旧来源，所以必须过滤整项。
4. 边的两个端点都必须是本次响应中通过上述证明的节点；悬空边必须删除。

节点和边按 ID 稳定排序。响应最多 200 个节点、2000 条边，每个 chunk content
最多 16384 UTF-8 bytes，整个紧凑 JSON 最多 6 MiB。上游自身截断、任何安全
过滤、条数裁剪或响应预算裁剪都会令 `is_truncated=true`。达到整体预算时只纳入
完整节点或边，不裁剪 sources 数组。图存储、chunk 存储或 metadata 读取异常
统一返回清洗后的 `502 knowledge graph could not be read`，不返回底层异常或凭据。

### Delete a candidate or ready version

`DELETE /internal/fusion/v1/documents/{document_id}/versions/{version_id}`

```json
{"document_id":"doc_123","version_id":"ver_123","state":"deleted"}
```

Deleting the current ready version requires the Fusion control-plane's
authorized pointer transition first; the fork otherwise returns `409`.

### Delete an entire Knowledge Base namespace

`DELETE /internal/fusion/v1/namespaces/{namespace}` is assertion-bound and
idempotently removes all version metadata plus every corresponding LightRAG
document ID. Version/title/source/content metadata is durable PostgreSQL state
in the dedicated `lightrag` schema, never process-local memory.
