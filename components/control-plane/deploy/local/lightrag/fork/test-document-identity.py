#!/usr/bin/env python3
"""Regression for Fusion's opt-in document identity on real LightRAG code."""

import asyncio
import os
import tempfile
import uuid
from urllib.parse import urlparse
from unittest.mock import AsyncMock, patch

import numpy as np

from lightrag import LightRAG
from lightrag.api import fusion_internal
from lightrag.utils import EmbeddingFunc
from lightrag.utils_pipeline import build_chunks_dict_from_chunking_result


async def _embedding(texts: list[str]) -> np.ndarray:
    return np.array([[float(len(text)), 1.0, 0.5, 0.25] for text in texts])


async def _llm(*_args, **_kwargs) -> str:
    raise AssertionError("process_options='!' must not invoke the LLM")


async def _new_rag(enabled: bool, use_pg: bool = False) -> LightRAG:
    params = {"fusion_document_identity": True} if enabled else {}
    storage = {}
    if use_pg:
        parsed = urlparse(os.environ["FUSION_TEST_POSTGRES_DSN"])
        os.environ.update(
            POSTGRES_HOST=parsed.hostname or "127.0.0.1",
            POSTGRES_PORT=str(parsed.port or 5432),
            POSTGRES_USER=parsed.username or "postgres",
            POSTGRES_PASSWORD=parsed.password or "",
            POSTGRES_DATABASE=(parsed.path or "/postgres").lstrip("/"),
        )
        storage = {"kv_storage": "PGKVStorage", "doc_status_storage": "PGDocStatusStorage"}
    rag = LightRAG(
        working_dir=tempfile.mkdtemp(prefix="fusion-native-identity-"),
        workspace="native_identity_test_" + uuid.uuid4().hex,
        addon_params=params,
        embedding_func=EmbeddingFunc(
            embedding_dim=4,
            max_token_size=8192,
            func=_embedding,
        ),
        llm_model_func=_llm,
        **storage,
    )
    await rag.initialize_storages()
    return rag


async def _shutdown(rag: LightRAG) -> None:
    await rag.finalize_storages()


def _field(record, name):
    return record.get(name) if isinstance(record, dict) else getattr(record, name)


async def _test_opt_in_identity() -> None:
    rag = await _new_rag(True)
    try:
        assert rag.addon_params.get("fusion_document_identity") is True
        body = "identical body across immutable Fusion builds"
        ids = ["doc-a-v1", "doc-b-v1", "doc-a-v2"]
        paths = [
            "org/o/knowledge/doc-a/v1/report.md",
            "org/o/knowledge/doc-b/v1/report.md",
            "org/o/knowledge/doc-a/v2/report.md",
        ]
        await rag.apipeline_enqueue_documents(
            [body, body, body],
            ids=ids,
            file_paths=paths,
            process_options="!",
        )
        await rag.apipeline_process_enqueue_documents()

        docs = await rag.full_docs.get_by_ids(ids)
        assert [doc["file_path"] for doc in docs] == paths
        statuses = await rag.doc_status.get_by_ids(ids)
        assert all(status is not None for status in statuses)
        assert all(
            str(_field(status, "status")) in {"processed", "DocStatus.PROCESSED"}
            for status in statuses
        )

        chunks_by_doc = {}
        for doc_id, status in zip(ids, statuses, strict=True):
            assert _field(status, "file_path") == paths[ids.index(doc_id)]
            chunk_ids = list(_field(status, "chunks_list") or [])
            assert chunk_ids
            chunks_by_doc[doc_id] = set(chunk_ids)
            records = await rag.text_chunks.get_by_ids(chunk_ids)
            assert all(record["full_doc_id"] == doc_id for record in records)
            assert all(record["file_path"] == paths[ids.index(doc_id)] for record in records)
        assert chunks_by_doc[ids[0]].isdisjoint(chunks_by_doc[ids[1]])
        assert chunks_by_doc[ids[0]].isdisjoint(chunks_by_doc[ids[2]])

        # Same external build id remains idempotent.
        await rag.apipeline_enqueue_documents(
            body,
            ids=ids[2],
            file_paths=paths[2],
            process_options="!",
        )
        repeated = await rag.doc_status.get_by_id(ids[2])
        assert set(_field(repeated, "chunks_list") or []) == chunks_by_doc[ids[2]]

        # Whole-document deletion must only remove the deleted build's chunks.
        await rag.adelete_by_doc_id(ids[0])
        assert all(
            record is None
            for record in await rag.text_chunks.get_by_ids(chunks_by_doc[ids[0]])
        )
        for surviving_id in ids[1:]:
            assert all(
                record is not None
                for record in await rag.text_chunks.get_by_ids(chunks_by_doc[surviving_id])
            )
    finally:
        await _shutdown(rag)


async def _test_opt_out_keeps_upstream_dedup() -> None:
    rag = await _new_rag(False)
    try:
        await rag.apipeline_enqueue_documents(
            ["first", "second"],
            ids=["ordinary-a", "ordinary-b"],
            file_paths=["one/report.md", "two/report.md"],
        )
        docs = await rag.full_docs.get_by_ids(["ordinary-a", "ordinary-b"])
        assert docs[0]["file_path"] == "report.md"
        assert docs[1] is None
    finally:
        await _shutdown(rag)


async def _test_rag_for_instance_bypasses_failed_content_twin() -> None:
    use_pg = bool(os.environ.get("FUSION_TEST_POSTGRES_DSN"))
    base = await _new_rag(False, use_pg=use_pg)

    async def no_resume(_rag, _namespace):
        return None

    original_resume = fusion_internal._resume_pending
    fusion_internal._resume_pending = no_resume
    namespace = "kb_native_rag_for_" + uuid.uuid4().hex
    try:
        # This case tests document identity in a namespace without a frozen embedding.
        with patch("lightrag.api.fusion_embedding.load_binding", AsyncMock(return_value=None)):
            rag = await fusion_internal._rag_for(base, namespace)
        assert rag.addon_params.get("fusion_document_identity") is True
        body = "same body as a historical failed build"
        await rag.apipeline_enqueue_documents(
            body,
            ids="doc-old-failed",
            file_paths="org/o/old/source.md",
            process_options="!",
        )
        await rag.apipeline_process_enqueue_documents()
        old_status = await rag.doc_status.get_by_id("doc-old-failed")
        old_doc = await rag.full_docs.get_by_id("doc-old-failed")
        assert "fusion_document_identity" not in old_doc
        old_status = dict(old_status)
        old_status["status"] = "failed"
        old_status["error_msg"] = "Identical content historical failure"
        await rag.doc_status.upsert({"doc-old-failed": old_status})

        await rag.apipeline_enqueue_documents(
            body,
            ids="doc-new-attempt",
            file_paths="org/o/new/source.md",
            process_options="!",
        )
        await rag.apipeline_process_enqueue_documents()
        new_status = await rag.doc_status.get_by_id("doc-new-attempt")
        new_doc = await rag.full_docs.get_by_id("doc-new-attempt")
        assert "fusion_document_identity" not in new_doc
        assert str(_field(new_status, "status")) in {"processed", "DocStatus.PROCESSED"}
        assert _field(new_status, "file_path") == "org/o/new/source.md"
    finally:
        fusion_internal._instances.pop(namespace, None)
        fusion_internal._recovery_started.discard(namespace)
        fusion_internal._resume_pending = original_resume
        if 'rag' in locals():
            await _shutdown(rag)
        await _shutdown(base)


def _test_native_chunk_contract() -> None:
    chunk = [{"content": "same chunk", "chunk_order_index": 0, "tokens": 2}]
    old = build_chunks_dict_from_chunking_result(
        chunk, doc_id="doc-a-v1", file_path="org/o/a/report.md"
    )
    new = build_chunks_dict_from_chunking_result(
        chunk, doc_id="doc-a-v2", file_path="org/o/a/report.md"
    )
    other = build_chunks_dict_from_chunking_result(
        chunk, doc_id="doc-b-v1", file_path="org/o/b/report.md"
    )
    assert set(old).isdisjoint(new)
    assert set(old).isdisjoint(other)
    assert next(iter(old.values()))["full_doc_id"] == "doc-a-v1"
    assert next(iter(new.values()))["full_doc_id"] == "doc-a-v2"


async def main() -> None:
    _test_native_chunk_contract()
    await _test_opt_out_keeps_upstream_dedup()
    await _test_opt_in_identity()
    await _test_rag_for_instance_bypasses_failed_content_twin()
    print("LightRAG Fusion native document identity regression passed")


if __name__ == "__main__":
    asyncio.run(main())
