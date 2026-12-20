"""Fusion-only, request-scoped LightRAG API.

This module is overlaid on the reviewed upstream source at image build time.
It deliberately creates one LightRAG instance per asserted Knowledge Base
namespace; a process-global workspace is never switched between requests.
"""

from __future__ import annotations

import asyncio
import base64
import hashlib
import io
import json
import math
import os
import re
import time
import uuid
from dataclasses import fields
from typing import Any
from urllib.parse import urlparse

import aioboto3
import asyncpg
import jwt
from botocore.config import Config as BotocoreConfig
from fastapi import APIRouter, Depends, HTTPException, Request
from pydantic import BaseModel, ConfigDict, Field
from pypdf import PdfReader

from lightrag import LightRAG
from lightrag.api.utils_api import get_combined_auth_dependency
from lightrag.base import QueryParam
from lightrag.constants import GRAPH_FIELD_SEP

_NAMESPACE = re.compile(r"^kb_[0-9a-f]{32}$")
_instances: dict[str, LightRAG] = {}
_instances_lock = asyncio.Lock()
_seen_request_ids: dict[str, int] = {}
_seen_request_ids_lock = asyncio.Lock()
_metadata_ready = False
_metadata_lock = asyncio.Lock()
_recovery_started: set[str] = set()
_processing_locks: dict[str, asyncio.Lock] = {}
_GRAPH_MAX_SOURCES = 16
_GRAPH_MAX_EDGES = 2_000
_GRAPH_CHUNK_BATCH = 512
_GRAPH_ITEM_BATCH = 16
_GRAPH_RESPONSE_MAX_BYTES = 6 * 1024 * 1024


class NamespaceEmbedding(BaseModel):
    model_config = ConfigDict(extra="forbid")
    model: str = Field(min_length=1, max_length=120)
    dimension: int = Field(gt=0, le=65536)
    binding_id: str = Field(pattern="^[0-9a-f]{64}$")


class EnsureNamespace(BaseModel):
    embedding: NamespaceEmbedding | None = Field(default=None)
    knowledge_base_id: str = Field(min_length=1, max_length=120)
    scope: str = Field(pattern="^(self|workspace|public)$")
    owner_id: str = Field(min_length=1, max_length=120)
    workspace_id: str | None = Field(default=None, max_length=120)


class Source(BaseModel):
    model_config = ConfigDict(extra="forbid")
    object_key: str = Field(min_length=1, max_length=1024)
    sha256: str = Field(pattern="^[0-9a-f]{64}$")
    content_type: str = Field(min_length=1, max_length=128)


class BuildVersion(BaseModel):
    model_config = ConfigDict(extra="forbid")
    version_id: str = Field(min_length=1, max_length=120)
    source: Source
    title: str | None = Field(default=None, max_length=512)
    previous_version_id: str | None = Field(default=None, max_length=120, alias="previousVersionID")


class Query(BaseModel):
    query: str = Field(min_length=1, max_length=32_000)
    mode: str = Field(default="hybrid", pattern="^(naive|local|global|hybrid|mix)$")
    top_k: int = Field(default=20, ge=1, le=100)
    include_evidence: bool = True


class GraphQuery(BaseModel):
    model_config = ConfigDict(extra="forbid")
    label: str = Field(default="*", min_length=1, max_length=256)
    max_depth: int = Field(default=2, ge=1, le=3)
    max_nodes: int = Field(default=100, ge=1, le=200)


def _body_hash(body: bytes) -> str:
    return hashlib.sha256(body).hexdigest()


def _ready_row_for_chunk(chunk: dict[str, Any], rows: list[Any]) -> Any | None:
    """Accept only a current serving build, with exact source provenance."""
    owner = str(chunk.get("full_doc_id", ""))
    chunk_id = str(chunk.get("chunk_id", ""))
    path = str(chunk.get("file_path", ""))
    for row in rows:
        build = str(row["build_id"])
        if path == row["source_object_key"] and (owner == build or chunk_id.startswith(build + "-")):
            return row
    return None


def _value(value: Any, name: str, default: Any = None) -> Any:
    if isinstance(value, dict):
        return value.get(name, default)
    try:
        return value[name]
    except (KeyError, TypeError):
        pass
    return getattr(value, name, default)


def _utf8_prefix(value: Any, max_bytes: int) -> str:
    text = str(value or "")
    encoded = text.encode("utf-8")
    if len(encoded) <= max_bytes:
        return text
    return encoded[:max_bytes].decode("utf-8", errors="ignore")


def _graph_source_ids(item: Any) -> list[str] | None:
    properties = _value(item, "properties", {})
    if not isinstance(properties, dict) or properties.get("truncate"):
        # LightRAG may summarize descriptions from more chunks than remain in
        # source_id after applying its provenance cap.  Such an item no longer
        # has a complete proof and must be rejected as a whole.
        return None
    source_id = properties.get("source_id")
    if not isinstance(source_id, str) or not source_id:
        return None
    source_ids = source_id.split(GRAPH_FIELD_SEP)
    if (
        not source_ids
        or len(source_ids) > _GRAPH_MAX_SOURCES
        or any(not source or len(source.encode("utf-8")) > 512 for source in source_ids)
    ):
        return None
    return sorted(set(source_ids))


def _ready_row_for_graph_chunk(
    chunk: dict[str, Any],
    rows: dict[tuple[str, str], Any],
) -> Any | None:
    """Require both immutable LightRAG document id and private object locator."""
    full_doc_id = str(chunk.get("full_doc_id", ""))
    file_path = str(chunk.get("file_path", ""))
    if not full_doc_id or not file_path:
        return None
    return rows.get((full_doc_id, file_path))


async def _graph_chunks(rag: LightRAG, source_ids: set[str]) -> dict[str, dict[str, Any]]:
    chunks: dict[str, dict[str, Any]] = {}
    ordered_ids = sorted(source_ids)
    for offset in range(0, len(ordered_ids), _GRAPH_CHUNK_BATCH):
        batch = ordered_ids[offset : offset + _GRAPH_CHUNK_BATCH]
        records = await rag.text_chunks.get_by_ids(batch)
        if not isinstance(records, list):
            raise RuntimeError("LightRAG chunk storage returned an invalid batch")
        for index, record in enumerate(records):
            if not isinstance(record, dict):
                continue
            chunk_id = str(record.get("id") or (batch[index] if index < len(batch) else ""))
            if chunk_id in source_ids:
                chunks[chunk_id] = record
    return chunks


def _graph_sources(
    source_ids: list[str] | None,
    chunks: dict[str, dict[str, Any]],
    ready_rows: dict[tuple[str, str], Any],
) -> list[dict[str, str]] | None:
    if not source_ids:
        return None
    sources: list[dict[str, str]] = []
    for chunk_id in source_ids:
        chunk = chunks.get(chunk_id)
        if chunk is None:
            continue
        row = _ready_row_for_graph_chunk(chunk, ready_rows)
        if row is None:
            continue
        sources.append(
            {
                "document_id": str(row["document_id"]),
                "version_id": str(row["version_id"]),
                "chunk_id": chunk_id,
                "content": _utf8_prefix(chunk.get("content", ""), 16_384),
            }
        )
    return sources or None


def _graph_label(node: Any) -> str:
    labels = _value(node, "labels", [])
    if isinstance(labels, list) and labels:
        return str(labels[0])
    properties = _value(node, "properties", {})
    if isinstance(properties, dict):
        return str(properties.get("entity_id", ""))
    return ""


async def _scoped_graph(
    rag: LightRAG,
    payload: GraphQuery,
    ready_rows: list[Any],
) -> dict[str, Any]:
    upstream = await rag.get_knowledge_graph(
        node_label=payload.label,
        max_depth=payload.max_depth,
        max_nodes=payload.max_nodes,
    )
    upstream_nodes = _value(upstream, "nodes", [])
    upstream_edges = _value(upstream, "edges", [])
    if not isinstance(upstream_nodes, list) or not isinstance(upstream_edges, list):
        raise RuntimeError("LightRAG graph storage returned an invalid graph")

    ready_index = {
        (str(row["build_id"]), str(row["source_object_key"])): row
        for row in ready_rows
    }

    is_truncated = bool(_value(upstream, "is_truncated", False))
    upstream_nodes.sort(key=lambda item: str(_value(item, "id", "")))
    upstream_edges.sort(key=lambda item: str(_value(item, "id", "")))
    if len(upstream_nodes) > payload.max_nodes:
        upstream_nodes = upstream_nodes[: payload.max_nodes]
        is_truncated = True
    if len(upstream_edges) > _GRAPH_MAX_EDGES:
        upstream_edges = upstream_edges[:_GRAPH_MAX_EDGES]
        is_truncated = True

    item_source_ids: dict[int, list[str] | None] = {}
    for item in [*upstream_nodes, *upstream_edges]:
        item_source_ids[id(item)] = _graph_source_ids(item)

    nodes: list[dict[str, Any]] = []
    response_size = len(
        json.dumps(
            {"nodes": [], "edges": [], "is_truncated": True},
            ensure_ascii=False,
            separators=(",", ":"),
        ).encode("utf-8")
    )
    stop = False
    seen_node_ids: set[str] = set()
    for offset in range(0, len(upstream_nodes), _GRAPH_ITEM_BATCH):
        group = upstream_nodes[offset : offset + _GRAPH_ITEM_BATCH]
        group_source_ids = {
            source_id
            for node in group
            for source_id in (item_source_ids[id(node)] or [])
        }
        chunks = await _graph_chunks(rag, group_source_ids)
        for node in group:
            properties = _value(node, "properties", {})
            node_id = str(_value(node, "id", ""))
            label = _graph_label(node)
            sources = _graph_sources(item_source_ids[id(node)], chunks, ready_index)
            mixed_provenance = sources is not None and len(sources) != len(
                item_source_ids[id(node)] or []
            )
            if mixed_provenance:
                # A retry writes shared graph provenance before its build becomes
                # serving.  Keep the contribution still proven by the serving
                # build, while making the partial provenance visible to callers.
                is_truncated = True
            if (
                not isinstance(properties, dict)
                or not node_id
                or node_id in seen_node_ids
                or len(node_id.encode("utf-8")) > 1_024
                or not label
                or sources is None
            ):
                is_truncated = True
                continue
            record = {
                "id": node_id,
                "label": _utf8_prefix(label, 4_096),
                "entity_type": ""
                if mixed_provenance
                else _utf8_prefix(properties.get("entity_type", ""), 512),
                "description": ""
                if mixed_provenance
                else _utf8_prefix(properties.get("description", ""), 32_768),
                "sources": sources,
            }
            record_size = len(
                json.dumps(record, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            ) + 1
            if response_size + record_size > _GRAPH_RESPONSE_MAX_BYTES:
                is_truncated = True
                stop = True
                break
            nodes.append(record)
            seen_node_ids.add(node_id)
            response_size += record_size
        if stop:
            break
    kept_node_ids = {node["id"] for node in nodes}

    edges: list[dict[str, Any]] = []
    seen_edge_ids: set[str] = set()
    if not stop:
        eligible_edges = []
        for edge in upstream_edges:
            source = str(_value(edge, "source", ""))
            target = str(_value(edge, "target", ""))
            if source not in kept_node_ids or target not in kept_node_ids:
                is_truncated = True
                continue
            eligible_edges.append(edge)
        for offset in range(0, len(eligible_edges), _GRAPH_ITEM_BATCH):
            group = eligible_edges[offset : offset + _GRAPH_ITEM_BATCH]
            group_source_ids = {
                source_id
                for edge in group
                for source_id in (item_source_ids[id(edge)] or [])
            }
            chunks = await _graph_chunks(rag, group_source_ids)
            for edge in group:
                properties = _value(edge, "properties", {})
                edge_id = str(_value(edge, "id", ""))
                source = str(_value(edge, "source", ""))
                target = str(_value(edge, "target", ""))
                sources = _graph_sources(item_source_ids[id(edge)], chunks, ready_index)
                mixed_provenance = sources is not None and len(sources) != len(
                    item_source_ids[id(edge)] or []
                )
                if mixed_provenance:
                    is_truncated = True
                if mixed_provenance:
                    weight = 0.0
                else:
                    try:
                        weight = (
                            float(properties.get("weight", 0.0))
                            if isinstance(properties, dict)
                            else math.nan
                        )
                    except (TypeError, ValueError):
                        weight = math.nan
                if (
                    not isinstance(properties, dict)
                    or not edge_id
                    or edge_id in seen_edge_ids
                    or len(edge_id.encode("utf-8")) > 2_048
                    or not math.isfinite(weight)
                    or sources is None
                ):
                    is_truncated = True
                    continue
                label = (
                    ""
                    if mixed_provenance
                    else properties.get("keywords") or _value(edge, "type", "")
                )
                record = {
                    "id": edge_id,
                    "source": source,
                    "target": target,
                    "label": _utf8_prefix(label, 4_096),
                    "description": ""
                    if mixed_provenance
                    else _utf8_prefix(properties.get("description", ""), 32_768),
                    "weight": weight,
                    "sources": sources,
                }
                record_size = len(
                    json.dumps(record, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
                ) + 1
                if response_size + record_size > _GRAPH_RESPONSE_MAX_BYTES:
                    is_truncated = True
                    stop = True
                    break
                edges.append(record)
                seen_edge_ids.add(edge_id)
                response_size += record_size
            if stop:
                break
    return {"nodes": nodes, "edges": edges, "is_truncated": is_truncated}


async def _assertion(request: Request) -> dict[str, Any]:
    token = request.headers.get("X-Fusion-Namespace-Assertion")
    key = os.environ.get("FUSION_NAMESPACE_ASSERTION_KEY", "")
    if not token or not key:
        raise HTTPException(401, "missing namespace assertion")
    try:
        claims = jwt.decode(token, key, algorithms=["HS256"], audience="lightrag-internal", issuer="fusion")
    except jwt.PyJWTError as exc:
        raise HTTPException(401, "invalid namespace assertion") from exc
    required = {"org_id", "namespace", "knowledge_base_id", "scope", "owner_id", "request_id", "exp", "method", "path", "body_sha256"}
    if not required.issubset(claims) or claims["org_id"] != os.environ.get("FUSION_ORG_ID"):
        raise HTTPException(403, "namespace assertion is not valid for this org")
    knowledge_base_id = str(claims["knowledge_base_id"])
    if not re.fullmatch(r"[0-9a-f]{32}", knowledge_base_id):
        raise HTTPException(403, "knowledge base id is not canonical")
    expected_namespace = f"kb_{knowledge_base_id}"
    if claims["method"] != request.method or claims["path"] != request.url.path or claims["namespace"] != expected_namespace or not _NAMESPACE.fullmatch(str(claims["namespace"])):
        raise HTTPException(403, "namespace assertion does not bind this request")
    if claims["scope"] not in {"self", "workspace", "public"} or (claims["scope"] == "workspace" and not claims.get("workspace_id")):
        raise HTTPException(403, "namespace assertion has invalid Knowledge Base scope")
    body = await request.body()
    if claims["body_sha256"] != _body_hash(body):
        raise HTTPException(403, "namespace assertion body hash mismatch")
    if int(claims["exp"]) <= int(time.time()):
        raise HTTPException(401, "namespace assertion expired")
    request_id = str(claims["request_id"])
    if not request_id or len(request_id) > 160:
        raise HTTPException(403, "namespace assertion request id is invalid")
    async with _seen_request_ids_lock:
        now = int(time.time())
        for seen_id, expires_at in list(_seen_request_ids.items()):
            if expires_at <= now:
                del _seen_request_ids[seen_id]
        if request_id in _seen_request_ids:
            raise HTTPException(409, "namespace assertion was already used")
        _seen_request_ids[request_id] = int(claims["exp"])
    return claims


async def _rag_for(base: LightRAG, namespace: str) -> LightRAG:
    created = False
    async with _instances_lock:
        instance = _instances.get(namespace)
        if instance is None:
            values = {field.name: getattr(base, field.name) for field in fields(base) if field.init and field.name != "workspace"}
            from lightrag.api.fusion_embedding import embedding_function, load_binding
            binding = await load_binding(_metadata_connection, namespace)
            if binding:
                values["embedding_func"] = embedding_function(binding, base.embedding_func)
            values["addon_params"] = {**values.get("addon_params", {}), "fusion_document_identity": True}
            instance = LightRAG(workspace=namespace, **values)
            await instance.initialize_storages()
            _instances[namespace] = instance
            created = True
    if created and namespace not in _recovery_started:
        _recovery_started.add(namespace)
        asyncio.create_task(_resume_pending(instance, namespace))
    return instance


async def _metadata_connection() -> asyncpg.Connection:
    """Connect only as the lightrag role; version state survives process restarts."""
    idle_timeout_seconds = max(
        60, int(os.environ.get("FUSION_METADATA_IDLE_SESSION_TIMEOUT_SECONDS", "60"))
    )
    connection = await asyncpg.connect(
        host=os.environ["POSTGRES_HOST"], port=int(os.environ.get("POSTGRES_PORT", "5432")),
        database=os.environ.get("POSTGRES_DATABASE", "fusion"), user=os.environ["POSTGRES_USER"],
        password=os.environ["POSTGRES_PASSWORD"], server_settings={
            "search_path": "lightrag,public",
            "idle_session_timeout": f"{idle_timeout_seconds}s",
        },
    )
    global _metadata_ready
    if not _metadata_ready:
        async with _metadata_lock:
            if not _metadata_ready:
                await connection.execute("""
                    CREATE TABLE IF NOT EXISTS lightrag.fusion_document_versions (
                      namespace text NOT NULL, document_id text NOT NULL, version_id text NOT NULL,
                      build_id text NOT NULL, title text, source_object_key text NOT NULL,
                      source_sha256 char(64) NOT NULL, source_content_type text NOT NULL,
                      extracted_content text NOT NULL, previous_version_id text,
                      state text NOT NULL, error_code text, created_at timestamptz NOT NULL DEFAULT now(),
                      updated_at timestamptz NOT NULL DEFAULT now(),
                      PRIMARY KEY (namespace, document_id, version_id)
                    )
                """)
                await connection.execute("ALTER TABLE lightrag.fusion_document_versions ADD COLUMN IF NOT EXISTS serving_build_id text")
                await connection.execute("""CREATE TABLE IF NOT EXISTS lightrag.fusion_namespace_embeddings (
                    namespace text PRIMARY KEY, binding jsonb NOT NULL
                )""")
                _metadata_ready = True
    return connection


def _record(row: asyncpg.Record) -> dict[str, Any]:
    return {
        "document_id": row["document_id"], "version_id": row["version_id"], "build_id": row["build_id"],
        "title": row["title"], "source": {"object_key": row["source_object_key"], "sha256": row["source_sha256"], "content_type": row["source_content_type"]},
        "state": row["state"], "error_code": _value(row, "error_code", None),
        "updated_at": row["updated_at"].isoformat(),
    }


def _source_from_record(row: asyncpg.Record) -> Source:
    return Source(
        object_key=row["source_object_key"],
        sha256=str(row["source_sha256"]).strip(),
        content_type=row["source_content_type"],
    )


async def _authoritative_build_state(rag: LightRAG, build_id: str, expected_file_path: str | None = None) -> tuple[str, str | None, bool]:
    """Map LightRAG's durable doc_status to the Fusion build contract.

    ``ainsert`` returning only means that the pipeline drain was invoked.  The
    drain records per-document failures in doc_status and may return while a
    different worker still owns the queue, so its return value is never proof
    that this build is searchable.
    """
    store = getattr(rag, "doc_status", None)
    if store is None:
        return "unknown", None, False
    strict = getattr(store, "get_by_id_strict", None)
    try:
        record = await (strict(build_id) if callable(strict) else store.get_by_id(build_id))
    except Exception:
        return "unknown", None, False
    if record is None:
        return "unknown", None, False
    raw_status = _value(record, "status", "")
    status = str(getattr(raw_status, "value", raw_status)).lower()
    if status == "processed":
        chunk_ids = _value(record, "chunks_list", [])
        if not isinstance(chunk_ids, list) or not chunk_ids:
            return "failed", "index_evidence_missing", True
        try:
            chunks = await rag.text_chunks.get_by_ids(chunk_ids)
        except Exception:
            return "unknown", None, False
        if len(chunks) != len(chunk_ids) or any(
            not isinstance(chunk, dict)
            or chunk.get("full_doc_id") != build_id
            or (expected_file_path is not None and chunk.get("file_path") != expected_file_path)
            for chunk in chunks
        ):
            return "failed", "index_evidence_missing", True
        return "ready", None, True
    if status == "failed":
        # Never expose the upstream error_msg: provider URLs, request bodies,
        # or credential-bearing diagnostics do not belong in this API.
        error = str(_value(record, "error_msg", "")).lower()
        code = "upstream_processing_failed"
        if re.search(r"(?:http(?: status)?\s*[:=]?\s*401\b|\b(?:status|error)(?: code)?\s*[:=]?\s*401\b|invalid api key|authentication(?: failed| error)?)", error):
            code = "model_authentication_failed"
        elif re.search(r"(?:http(?: status)?\s*[:=]?\s*429\b|\b(?:status|error)(?: code)?\s*[:=]?\s*429\b|\brate[ -]?limit(?:ed|ing)?\b|hydrate_cooldown)", error):
            code = "model_rate_limited"
        elif "timeout" in error or "timed out" in error:
            code = "model_timeout"
        elif "dimension" in error:
            code = "embedding_dimension_mismatch"
        return "failed", code, True
    return "indexing", None, True


def _may_promote_observed_build(stored_state: str, observed_state: str) -> bool:
    return stored_state in {"queued", "parsing", "indexing"} and observed_state == "ready"


def _s3_client_config(endpoint: str) -> BotocoreConfig:
    candidate = endpoint.strip()
    if candidate and "://" not in candidate:
        candidate = f"https://{candidate}"
    host = (urlparse(candidate).hostname or "").lower()
    if (
        host == "aliyuncs.com"
        or host.endswith(".aliyuncs.com")
        or host == "amazonaws.com"
        or host.endswith(".amazonaws.com")
    ):
        return BotocoreConfig(s3={"addressing_style": "virtual"})
    return BotocoreConfig()


async def _read_object(source: Source, assertion: dict[str, Any]) -> bytes:
    org_prefix = f"org/{assertion['org_id']}/knowledge/"
    if not source.object_key.startswith(org_prefix) or ".." in source.object_key.split("/"):
        raise HTTPException(403, "object key is outside the asserted organization")
    endpoint = os.environ.get("FUSION_S3_ENDPOINT")
    bucket = os.environ.get("FUSION_S3_BUCKET")
    access_key = os.environ.get("FUSION_S3_ACCESS_KEY")
    secret_key = os.environ.get("FUSION_S3_SECRET_KEY")
    if not all((endpoint, bucket, access_key, secret_key)):
        raise HTTPException(503, "object storage is not configured")
    session = aioboto3.Session()
    try:
        async with session.client(
            "s3",
            endpoint_url=endpoint,
            aws_access_key_id=access_key,
            aws_secret_access_key=secret_key,
            region_name=os.environ.get("FUSION_S3_REGION", "us-east-1"),
            config=_s3_client_config(endpoint),
        ) as client:
            response = await client.get_object(Bucket=bucket, Key=source.object_key)
            body = await response["Body"].read()
    except Exception as exc:
        raise HTTPException(502, "authorized object could not be read") from exc
    if len(body) > int(os.environ.get("FUSION_SOURCE_MAX_BYTES", str(20 * 1024 * 1024))):
        raise HTTPException(413, "source object exceeds the configured size limit")
    if _body_hash(body) != source.sha256:
        raise HTTPException(409, "source object hash does not match the asserted version")
    return body


async def _extract_text(rag: LightRAG, source: Source, body: bytes) -> str:
    content_type = source.content_type.lower().split(";", 1)[0]
    if content_type in {"text/plain", "text/markdown"}:
        return body.decode("utf-8", errors="strict")
    if content_type == "application/pdf":
        try:
            text = "\n".join(page.extract_text() or "" for page in PdfReader(io.BytesIO(body)).pages)
        except Exception as exc:
            raise HTTPException(422, "PDF text extraction failed") from exc
        if text.strip():
            return text
        raise HTTPException(422, "PDF contains no extractable text")
    if content_type in {"image/png", "image/jpeg", "image/webp"}:
        vlm = getattr(rag, "role_llm_funcs", {}).get("vlm")
        if not getattr(rag, "vlm_process_enable", False) or vlm is None:
            raise HTTPException(503, "image extraction requires the configured VLM role")
        try:
            return await vlm(
                "Extract all legible text and describe the factual content of this image for retrieval.",
                stream=False,
                image_inputs=[{"base64": base64.b64encode(body).decode("ascii"), "mime_type": content_type, "source_id": source.object_key, "modality": "image"}],
            )
        except Exception as exc:
            raise HTTPException(502, "image extraction failed") from exc
    if content_type.startswith(("audio/", "video/")):
        raise HTTPException(415, "audio and video sources are not supported")
    raise HTTPException(415, "only txt, markdown, PDF, PNG, JPEG and WebP sources are supported")


async def _process_version(rag: LightRAG, namespace: str, document_id: str, payload: BuildVersion, assertion: dict[str, Any], build_id: str | None = None) -> None:
    # Queued documents wait in memory, not in dozens of idle DB sessions.
    async with _processing_locks.setdefault(namespace, asyncio.Lock()):
        await _process_version_locked(rag, namespace, document_id, payload, assertion, build_id)


async def _run_with_advisory_keepalive(connection: Any, operation: Any) -> Any:
    """Keep the session lock observable while a remote operation is running."""
    task = asyncio.create_task(operation)
    interval = max(1.0, float(os.environ.get("FUSION_INDEX_LOCK_KEEPALIVE_SECONDS", "15")))
    try:
        while True:
            done, _ = await asyncio.wait({task}, timeout=interval)
            if task in done:
                return await task
            await asyncio.wait_for(connection.execute("SELECT 1"), timeout=interval)
    except BaseException:
        task.cancel()
        try:
            await task
        except BaseException:
            pass
        raise


async def _load_source_text(
    rag: LightRAG, source: Source, assertion: dict[str, Any]
) -> str:
    return await _extract_text(rag, source, await _read_object(source, assertion))


async def _process_version_locked(
    rag: LightRAG,
    namespace: str,
    document_id: str,
    payload: BuildVersion,
    assertion: dict[str, Any],
    build_id: str | None = None,
) -> None:
    connection = await _metadata_connection()
    old_build_ids: list[str] = []
    build_id = build_id or f"doc-{document_id}-{payload.version_id}"
    try:
        # One writer per namespace, including overlapping rollout processes.
        # The session lock is released when this connection closes on any exit.
        await connection.execute("SELECT pg_advisory_lock(hashtextextended($1, 0))", "fusion-index:" + namespace)
        claimed = await connection.fetchrow(
            """UPDATE lightrag.fusion_document_versions current SET state='parsing', updated_at=now()
               WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                 AND build_id=$4 AND state IN ('queued','parsing','indexing','failed')
                 AND NOT EXISTS (
                   SELECT 1 FROM lightrag.fusion_document_versions newer
                   WHERE newer.namespace=current.namespace
                     AND newer.document_id=current.document_id
                     AND newer.created_at > current.created_at
                     AND newer.state NOT IN ('cancelled','deleted','superseded')
                 ) RETURNING *""",
            namespace, document_id, payload.version_id, build_id,
        )
        if claimed is None:
            return
        previous_serving = claimed.get("serving_build_id")
        if previous_serving and previous_serving != build_id:
            old_build_ids.append(previous_serving)
        build_state, failure_code, checked = await _authoritative_build_state(rag, build_id, payload.source.object_key)
        if build_state != "ready":
            text = await _run_with_advisory_keepalive(
                connection,
                _load_source_text(rag, payload.source, assertion),
            )
            indexing = await connection.fetchrow(
                """UPDATE lightrag.fusion_document_versions
                   SET extracted_content=$4, state='indexing', updated_at=now()
                   WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                     AND build_id=$5 AND state IN ('queued','parsing','indexing') RETURNING state""",
                namespace, document_id, payload.version_id, text, build_id,
            )
            if indexing is None:
                return
            await _run_with_advisory_keepalive(
                connection,
                rag.ainsert(text, ids=build_id, file_paths=payload.source.object_key),
            )
            build_state, failure_code, checked = await _authoritative_build_state(
                rag, build_id, payload.source.object_key
            )
        if build_state != "ready":
            if not checked:
                build_state, failure_code, checked = "failed", "index_status_unavailable", True
            if checked:
                await connection.execute(
                    """UPDATE lightrag.fusion_document_versions SET state=$4, error_code=$5, updated_at=now()
                       WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                         AND build_id=$6 AND state IN ('queued','parsing','indexing')""",
                    namespace, document_id, payload.version_id, build_state, failure_code, build_id,
                )
            return
        async with connection.transaction():
            promoted = await connection.fetchrow(
                """UPDATE lightrag.fusion_document_versions current SET state='ready', serving_build_id=build_id, error_code=NULL, updated_at=now()
                   WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                     AND build_id=$4 AND state IN ('queued','parsing','indexing')
                     AND NOT EXISTS (
                       SELECT 1 FROM lightrag.fusion_document_versions newer
                       WHERE newer.namespace=current.namespace AND newer.document_id=current.document_id
                         AND newer.created_at > current.created_at
                         AND newer.state NOT IN ('cancelled','deleted','superseded')
                     )
                   RETURNING *""",
                namespace, document_id, payload.version_id, build_id,
            )
            if promoted is None:
                return
            old_rows = await connection.fetch(
                """SELECT build_id FROM lightrag.fusion_document_versions
                   WHERE namespace=$1 AND document_id=$2 AND version_id<>$3 AND state='ready'""",
                namespace, document_id, payload.version_id,
            )
            old_build_ids.extend(row["build_id"] for row in old_rows)
            await connection.execute(
                """UPDATE lightrag.fusion_document_versions SET state='superseded', updated_at=now()
                   WHERE namespace=$1 AND document_id=$2 AND version_id<>$3 AND state='ready'""",
                namespace, document_id, payload.version_id,
            )
        # The metadata switch above is authoritative and atomic for Recall.
        # Physical cleanup is best-effort because queries filter out every
        # chunk whose source object is not the current ready version.
        for old_build_id in old_build_ids:
            try:
                await rag.adelete_by_doc_id(old_build_id)
            except Exception:
                pass
    except Exception:
        # The advisory-lock session can be reset while a model call is running.
        # Failure recording must never reuse that broken connection, otherwise
        # one lost session terminates the namespace recovery loop.
        try:
            await connection.close()
        except Exception:
            pass
        recovery_connection = await _metadata_connection()
        try:
            await recovery_connection.execute(
                "SELECT pg_advisory_lock(hashtextextended($1, 0))",
                "fusion-index:" + namespace,
            )
            recovered_state, _, recovered_checked = await _authoritative_build_state(
                rag, build_id, payload.source.object_key
            )
            if recovered_checked and recovered_state == "ready":
                async with recovery_connection.transaction():
                    promoted = await recovery_connection.fetchrow(
                        """UPDATE lightrag.fusion_document_versions current
                           SET state='ready', serving_build_id=build_id, error_code=NULL, updated_at=now()
                           WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                             AND build_id=$4 AND state IN ('queued','parsing','indexing','failed')
                             AND NOT EXISTS (
                               SELECT 1 FROM lightrag.fusion_document_versions newer
                               WHERE newer.namespace=current.namespace AND newer.document_id=current.document_id
                                 AND newer.created_at > current.created_at
                                 AND newer.state NOT IN ('cancelled','deleted','superseded')
                             ) RETURNING build_id""",
                        namespace,
                        document_id,
                        payload.version_id,
                        build_id,
                    )
                    if promoted is not None:
                        await recovery_connection.execute(
                            """UPDATE lightrag.fusion_document_versions
                               SET state='superseded', updated_at=now()
                               WHERE namespace=$1 AND document_id=$2 AND version_id<>$3
                                 AND state='ready'""",
                            namespace,
                            document_id,
                            payload.version_id,
                        )
            else:
                await recovery_connection.execute(
                    """UPDATE lightrag.fusion_document_versions SET state='failed', error_code='build_failed', updated_at=now()
                       WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                         AND build_id=$4 AND state IN ('queued','parsing','indexing')""",
                    namespace, document_id, payload.version_id, build_id,
                )
        finally:
            await recovery_connection.close()
    finally:
        await connection.close()


async def _resume_pending(rag: LightRAG, namespace: str) -> None:
    connection = await _metadata_connection()
    try:
        rows = await connection.fetch(
            """SELECT * FROM lightrag.fusion_document_versions
               WHERE namespace=$1 AND state IN ('queued','parsing','indexing','failed')
               ORDER BY CASE WHEN state='failed' THEN 0 ELSE 1 END, created_at""",
            namespace,
        )
    finally:
        await connection.close()
    assertion = {"org_id": os.environ.get("FUSION_ORG_ID", "")}
    for row in rows:
        try:
            if row["state"] == "failed":
                state, _, checked = await _authoritative_build_state(
                    rag, row["build_id"], row["source_object_key"]
                )
                if not checked or state != "ready":
                    continue
            payload = BuildVersion(
                version_id=row["version_id"],
                title=row["title"],
                source=_source_from_record(row),
                previousVersionID=row["previous_version_id"],
            )
            await _process_version(
                rag, namespace, row["document_id"], payload, assertion, row["build_id"]
            )
        except Exception:
            # A single corrupt row or transient connection failure must not stop
            # the durable recovery scan for the remaining namespace queue.
            continue


async def _queue_retry(connection, rag, namespace: str, document_id: str, version_id: str):
    async with connection.transaction():
        row = await connection.fetchrow(
            "SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2 AND version_id=$3 FOR UPDATE",
            namespace, document_id, version_id,
        )
        if row is None:
            raise HTTPException(404, "document version not found")
        newer = await connection.fetchrow(
            """SELECT 1 FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2
               AND created_at>$3 AND state NOT IN ('deleted','superseded','cancelled') LIMIT 1""",
            namespace, document_id, row["created_at"],
        )
        if newer or row["state"] in {"deleted", "superseded", "cancelled"}:
            raise HTTPException(409, "document version is no longer current")
        # The server persists acceptance before spawning work. Retries after a
        # lost response reuse that generation rather than multiplying LLM jobs.
        if row["state"] in {"queued", "parsing", "indexing"}:
            return row, False
        state, _, checked = await _authoritative_build_state(rag, row["build_id"], row["source_object_key"])
        serving = row.get("serving_build_id")
        if checked and state == "ready":
            serving = row["build_id"]
        build_id = f"doc-{document_id}-{version_id}-attempt-{uuid.uuid4().hex}"
        row = await connection.fetchrow(
            """UPDATE lightrag.fusion_document_versions SET build_id=$4, serving_build_id=$5,
               state='queued', error_code=NULL, updated_at=now()
               WHERE namespace=$1 AND document_id=$2 AND version_id=$3 RETURNING *""",
            namespace, document_id, version_id, build_id, serving,
        )
        return row, True


async def _serving_content_row(connection, namespace: str, document_id: str):
    return await connection.fetchrow("""
      SELECT *, COALESCE(serving_build_id, build_id) AS build_id
      FROM lightrag.fusion_document_versions
      WHERE namespace=$1 AND document_id=$2
        AND (state='ready' OR serving_build_id IS NOT NULL)
        AND state NOT IN ('deleted','superseded','cancelled')
      ORDER BY updated_at DESC LIMIT 1
    """, namespace, document_id)


async def _delete_version_builds(rag, namespace: str, document_id: str, version_id: str):
    async with _processing_locks.setdefault(namespace, asyncio.Lock()):
        connection = await _metadata_connection()
        try:
            await connection.execute("SELECT pg_advisory_lock(hashtextextended($1, 0))", "fusion-index:" + namespace)
            row = await connection.fetchrow(
                "SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2 AND version_id=$3 FOR UPDATE",
                namespace, document_id, version_id,
            )
            if row is None:
                raise HTTPException(404, "document version not found")
            for build_id in dict.fromkeys(filter(None, (row["build_id"], row.get("serving_build_id")))):
                await rag.adelete_by_doc_id(build_id)
            await connection.execute("UPDATE lightrag.fusion_document_versions SET state='deleted', serving_build_id=NULL, updated_at=now() WHERE namespace=$1 AND document_id=$2 AND version_id=$3", namespace, document_id, version_id)
        finally:
            await connection.close()


async def _delete_namespace_builds(rag, namespace: str):
    async with _processing_locks.setdefault(namespace, asyncio.Lock()):
        connection = await _metadata_connection()
        try:
            await connection.execute("SELECT pg_advisory_lock(hashtextextended($1, 0))", "fusion-index:" + namespace)
            rows = await connection.fetch("SELECT build_id, serving_build_id FROM lightrag.fusion_document_versions WHERE namespace=$1 AND state != 'deleted' FOR UPDATE", namespace)
            build_ids = dict.fromkeys(
                build_id
                for row in rows
                for build_id in (row["build_id"], row.get("serving_build_id"))
                if build_id
            )
            for build_id in build_ids:
                await rag.adelete_by_doc_id(build_id)
            await connection.execute("DELETE FROM lightrag.fusion_document_versions WHERE namespace=$1", namespace)
            _instances.pop(namespace, None)
            _recovery_started.discard(namespace)
        finally:
            await connection.close()


def create_fusion_internal_router(base_rag: LightRAG, api_key: str | None) -> APIRouter:
    router = APIRouter(prefix="/internal/fusion/v1", tags=["fusion-internal"])
    api_auth = get_combined_auth_dependency(api_key)

    async def claims(request: Request, _: Any = Depends(api_auth)) -> dict[str, Any]:
        return await _assertion(request)

    @router.put("/namespaces/{namespace}")
    async def ensure_namespace(namespace: str, payload: EnsureNamespace, assertion: dict[str, Any] = Depends(claims)):
        if (
            namespace != assertion["namespace"]
            or payload.knowledge_base_id != assertion["knowledge_base_id"]
            or payload.scope != assertion["scope"]
            or payload.owner_id != assertion["owner_id"]
            or payload.workspace_id != assertion.get("workspace_id")
        ):
            raise HTTPException(403, "namespace does not match assertion")
        from lightrag.api.fusion_embedding import freeze_binding
        binding = payload.embedding.model_dump() if payload.embedding is not None else None
        await freeze_binding(_metadata_connection, namespace, binding)
        await _rag_for(base_rag, namespace)
        result = {"namespace": namespace, "status": "ready"}
        if binding is not None:
            result["embedding"] = binding
        return result

    @router.post("/documents/{document_id}/versions")
    async def build_version(document_id: str, payload: BuildVersion, assertion: dict[str, Any] = Depends(claims)):
        rag = await _rag_for(base_rag, assertion["namespace"])
        internal_id = f"doc-{document_id}-{payload.version_id}"
        connection = await _metadata_connection()
        try:
            if payload.previous_version_id:
                previous = await connection.fetchrow(
                    """SELECT 1 FROM lightrag.fusion_document_versions
                       WHERE namespace=$1 AND document_id=$2 AND version_id=$3 AND state='ready'""",
                    assertion["namespace"], document_id, payload.previous_version_id,
                )
                if previous is None:
                    raise HTTPException(409, "previous ready version does not exist")
            row = await connection.fetchrow("""
                INSERT INTO lightrag.fusion_document_versions
                (namespace,document_id,version_id,build_id,title,source_object_key,source_sha256,source_content_type,extracted_content,previous_version_id,state)
                VALUES($1,$2,$3,$4,$5,$6,$7,$8,'',$9,'queued')
                ON CONFLICT(namespace,document_id,version_id) DO NOTHING
                RETURNING *
            """, assertion["namespace"], document_id, payload.version_id, internal_id, payload.title, payload.source.object_key,
                 payload.source.sha256, payload.source.content_type, payload.previous_version_id)
            accepted = row is not None
            if row is None:
                row = await connection.fetchrow("SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2 AND version_id=$3", assertion["namespace"], document_id, payload.version_id)
                if row["source_object_key"] != payload.source.object_key or str(row["source_sha256"]).strip() != payload.source.sha256 or row["source_content_type"] != payload.source.content_type:
                    raise HTTPException(409, "published source is immutable")
        finally:
            await connection.close()
        if accepted:
            asyncio.create_task(_process_version(rag, assertion["namespace"], document_id, payload, dict(assertion), row["build_id"]))
        return _record(row)

    @router.post("/documents/{document_id}/versions/{version_id}/retry")
    async def retry_version(document_id: str, version_id: str, assertion: dict[str, Any] = Depends(claims)):
        rag = await _rag_for(base_rag, assertion["namespace"])
        connection = await _metadata_connection()
        try:
            row, accepted = await _queue_retry(connection, rag, assertion["namespace"], document_id, version_id)
        finally:
            await connection.close()
        if accepted:
            payload = BuildVersion(version_id=version_id, title=row["title"], source=_source_from_record(row), previousVersionID=row["previous_version_id"])
            asyncio.create_task(_process_version(rag, assertion["namespace"], document_id, payload, dict(assertion), row["build_id"]))
        return _record(row)

    @router.get("/documents")
    async def list_versions(state: str | None = None, limit: int = 100, assertion: dict[str, Any] = Depends(claims)):
        if limit < 1 or limit > 1000:
            raise HTTPException(422, "limit must be between 1 and 1000")
        await _rag_for(base_rag, assertion["namespace"])
        connection = await _metadata_connection()
        try:
            rows = await connection.fetch("""
              SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND ($2::text IS NULL OR state=$2)
              ORDER BY updated_at DESC LIMIT $3
            """, assertion["namespace"], state, limit)
            return {"items": [_record(row) for row in rows], "next_cursor": None}
        finally:
            await connection.close()

    @router.get("/documents/{document_id}/versions/{version_id}/build")
    async def build_status(document_id: str, version_id: str, assertion: dict[str, Any] = Depends(claims)):
        rag = await _rag_for(base_rag, assertion["namespace"])
        connection = await _metadata_connection()
        try:
            row = await connection.fetchrow("SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2 AND version_id=$3", assertion["namespace"], document_id, version_id)
            if row is None:
                raise HTTPException(404, "document version not found")
            stored_state = str(row["state"])
            state, error_code, checked = await _authoritative_build_state(rag, row["build_id"], row["source_object_key"])
            if stored_state in {"queued", "parsing"}:
                state, error_code, checked = stored_state, None, True
            elif stored_state in {"failed", "cancelled", "superseded", "deleted"}:
                state, error_code, checked = stored_state, row["error_code"], True
            elif checked and _may_promote_observed_build(stored_state, state):
                async with connection.transaction():
                    promoted = await connection.fetchrow(
                        """UPDATE lightrag.fusion_document_versions current SET state='ready', serving_build_id=build_id, error_code=NULL, updated_at=now()
                           WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                             AND build_id=$4 AND state IN ('queued','parsing','indexing')
                             AND NOT EXISTS (
                               SELECT 1 FROM lightrag.fusion_document_versions newer
                               WHERE newer.namespace=current.namespace AND newer.document_id=current.document_id
                                 AND newer.created_at > current.created_at
                                 AND newer.state NOT IN ('cancelled','deleted','superseded')
                             )
                           RETURNING *""",
                        assertion["namespace"], document_id, version_id, row["build_id"],
                    )
                    if promoted is not None:
                        row = promoted
                        await connection.execute(
                            """UPDATE lightrag.fusion_document_versions SET state='superseded', updated_at=now()
                               WHERE namespace=$1 AND document_id=$2 AND version_id<>$3 AND state='ready'""",
                            assertion["namespace"], document_id, version_id,
                        )
                    else:
                        row = await connection.fetchrow(
                            "SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2 AND version_id=$3",
                            assertion["namespace"], document_id, version_id,
                        )
                        state, error_code = str(row["state"]), row["error_code"]
            elif checked and state == "failed" and stored_state not in {"failed", "cancelled"}:
                row = await connection.fetchrow(
                    """UPDATE lightrag.fusion_document_versions SET state='failed', error_code=$4, updated_at=now()
                       WHERE namespace=$1 AND document_id=$2 AND version_id=$3
                         AND build_id=$5 AND state IN ('queued','parsing','indexing','ready') RETURNING *""",
                    assertion["namespace"], document_id, version_id, error_code, row["build_id"],
                )
                if row is None:
                    row = await connection.fetchrow(
                        "SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2 AND version_id=$3",
                        assertion["namespace"], document_id, version_id,
                    )
                    state, error_code = str(row["state"]), row["error_code"]
            response = {**_record(row), "state": state, "phase": state, "error": error_code, "error_code": error_code}
            if checked:
                response["checked_at"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
            return response
        finally:
            await connection.close()

    @router.get("/documents/{document_id}/content")
    async def document_content(document_id: str, assertion: dict[str, Any] = Depends(claims)):
        connection = await _metadata_connection()
        try:
            row = await _serving_content_row(connection, assertion["namespace"], document_id)
            if row is None:
                raise HTTPException(404, "ready document content not found")
            return {**_record(row), "text": row["extracted_content"]}
        finally:
            await connection.close()

    @router.post("/query")
    async def query(payload: Query, assertion: dict[str, Any] = Depends(claims)):
        rag = await _rag_for(base_rag, assertion["namespace"])
        result = await rag.aquery_data(payload.query, QueryParam(mode=payload.mode, top_k=payload.top_k))
        chunks = result.get("data", {}).get("chunks", []) if payload.include_evidence else []
        connection = await _metadata_connection()
        try:
            rows = await connection.fetch(
                """SELECT *, COALESCE(serving_build_id, build_id) AS build_id FROM lightrag.fusion_document_versions
                   WHERE namespace=$1 AND (state='ready' OR serving_build_id IS NOT NULL) AND state NOT IN ('deleted','superseded','cancelled')""",
                assertion["namespace"],
            )
        finally:
            await connection.close()
        evidence = []
        chunk_ids = [str(chunk.get("chunk_id", "")) for chunk in chunks]
        stored_chunks = await rag.text_chunks.get_by_ids(chunk_ids) if chunk_ids else []
        for rank, chunk in enumerate(chunks):
            stored = stored_chunks[rank] if rank < len(stored_chunks) else None
            if not isinstance(stored, dict):
                continue
            chunk = {**chunk, "full_doc_id": stored.get("full_doc_id"), "file_path": stored.get("file_path")}
            row = _ready_row_for_chunk(chunk, rows)
            if row is None:
                continue
            evidence.append({
                "document_id": row["document_id"],
                "version_id": row["version_id"],
                "chunk_id": chunk.get("chunk_id", ""),
                "title": row["title"] or row["source_object_key"].rsplit("/", 1)[-1],
                "score": float(chunk.get("score", 1.0 / (rank + 1))),
                "content": chunk.get("content", ""),
                "metadata": {
                    "filePath": chunk.get("file_path", ""),
                    "referenceId": chunk.get("reference_id", ""),
                },
            })
            if len(evidence) >= payload.top_k:
                break
        return {"evidence": evidence}

    @router.post("/graph")
    async def graph(payload: GraphQuery, assertion: dict[str, Any] = Depends(claims)):
        """Return only graph records wholly proven by current ready chunks."""
        try:
            rag = await _rag_for(base_rag, assertion["namespace"])
            connection = await _metadata_connection()
            try:
                ready_rows = await connection.fetch(
                    """SELECT document_id, version_id, COALESCE(serving_build_id, build_id) AS build_id, source_object_key
                       FROM lightrag.fusion_document_versions
                       WHERE namespace=$1 AND (state='ready' OR serving_build_id IS NOT NULL) AND state NOT IN ('deleted','superseded','cancelled')""",
                    assertion["namespace"],
                )
            finally:
                await connection.close()
            return await _scoped_graph(rag, payload, ready_rows)
        except Exception as exc:
            raise HTTPException(502, "knowledge graph could not be read") from exc

    @router.delete("/documents/{document_id}/versions/{version_id}")
    async def delete_version(document_id: str, version_id: str, assertion: dict[str, Any] = Depends(claims)):
        rag = await _rag_for(base_rag, assertion["namespace"])
        await _delete_version_builds(rag, assertion["namespace"], document_id, version_id)
        return {"document_id": document_id, "version_id": version_id, "state": "deleted"}

    @router.delete("/namespaces/{namespace}")
    async def delete_namespace(namespace: str, assertion: dict[str, Any] = Depends(claims)):
        if namespace != assertion["namespace"]:
            raise HTTPException(403, "namespace does not match assertion")
        rag = await _rag_for(base_rag, namespace)
        await _delete_namespace_builds(rag, namespace)
        return {"namespace": namespace, "state": "deleted"}

    return router
