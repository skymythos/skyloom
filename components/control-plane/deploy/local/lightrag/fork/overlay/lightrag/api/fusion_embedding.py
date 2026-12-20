"""Immutable namespace embedding bindings without storing provider secrets."""

from __future__ import annotations

import asyncio
import json
import os
import re
import urllib.request
from typing import Any

from fastapi import HTTPException


def validate_binding(namespace: str, value: dict[str, Any]) -> None:
    if set(value) != {"model", "dimension", "binding_id"}:
        raise HTTPException(422, "invalid embedding binding")
    if value["model"] != "fusion-kb:" + namespace:
        raise HTTPException(403, "embedding namespace mismatch")
    if not isinstance(value["dimension"], int) or not 0 < value["dimension"] <= 65536:
        raise HTTPException(422, "invalid embedding dimension")
    if not isinstance(value["binding_id"], str) or not re.fullmatch(r"[0-9a-f]{64}", value["binding_id"]):
        raise HTTPException(422, "invalid embedding binding id")
    if not os.environ.get("LLM_BINDING_HOST") or not os.environ.get("LLM_BINDING_API_KEY"):
        raise HTTPException(503, "workspace embedding bridge is unavailable")


async def freeze_binding(connect, namespace: str, value: dict[str, Any] | None) -> None:
    if value is not None:
        validate_binding(namespace, value)
    desired = value or {}
    connection = await connect()
    try:
        async with connection.transaction():
            current = await connection.fetchval(
                "SELECT binding FROM lightrag.fusion_namespace_embeddings WHERE namespace=$1 FOR UPDATE",
                namespace,
            )
            if current is None and value is not None:
                indexed = await connection.fetchval(
                    "SELECT EXISTS(SELECT 1 FROM lightrag.fusion_document_versions WHERE namespace=$1)",
                    namespace,
                )
                if indexed:
                    raise HTTPException(409, "existing index requires an explicit rebuild")
            await connection.execute(
                "INSERT INTO lightrag.fusion_namespace_embeddings(namespace,binding) VALUES($1,$2::jsonb) ON CONFLICT DO NOTHING",
                namespace, json.dumps(desired, sort_keys=True),
            )
            current = await connection.fetchval(
                "SELECT binding FROM lightrag.fusion_namespace_embeddings WHERE namespace=$1",
                namespace,
            )
            current = json.loads(current) if isinstance(current, str) else current
            if current != desired:
                raise HTTPException(409, "embedding binding is immutable; rebuild the index")
    finally:
        await connection.close()


async def load_binding(connect, namespace: str) -> dict[str, Any] | None:
    connection = await connect()
    try:
        value = await connection.fetchval(
            "SELECT binding FROM lightrag.fusion_namespace_embeddings WHERE namespace=$1", namespace,
        )
        value = json.loads(value) if isinstance(value, str) else value
        return value or None
    finally:
        await connection.close()


def _request_vectors(binding: dict[str, Any], texts: list[str]) -> list[list[float]]:
    base_url = os.environ["LLM_BINDING_HOST"].rstrip("/")
    token = os.environ["LLM_BINDING_API_KEY"]
    body = json.dumps({"model": binding["model"], "input": texts}).encode()
    request = urllib.request.Request(
        base_url + "/embeddings", data=body, method="POST",
        headers={"Content-Type": "application/json", "Authorization": "Bearer " + token},
    )
    # Service credentials must stay at the configured private model bridge.
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, req, fp, code, msg, headers, newurl):
            return None

    opener = urllib.request.build_opener(NoRedirect)
    with opener.open(request, timeout=180) as response:
        payload = json.loads(response.read(8 * 1024 * 1024 + 1))
    vectors = sorted(payload["data"], key=lambda item: item["index"])
    if len(vectors) != len(texts):
        raise ValueError("embedding response count mismatch")
    if any(item["index"] != index or len(item["embedding"]) != binding["dimension"] for index, item in enumerate(vectors)):
        raise ValueError("embedding response dimension mismatch")
    return [item["embedding"] for item in vectors]


def embedding_function(binding: dict[str, Any], original):
    import numpy as np
    from lightrag.utils import EmbeddingFunc

    async def embed(texts: list[str], **_kwargs):
        vectors = await asyncio.to_thread(_request_vectors, binding, texts)
        values = np.asarray(vectors, dtype=np.float32)
        if not np.isfinite(values).all():
            raise ValueError("invalid embedding response")
        return values

    return EmbeddingFunc(
        embedding_dim=binding["dimension"], max_token_size=original.max_token_size,
        # A bounded model suffix keeps PostgreSQL identifiers below 63 bytes.
        model_name="fws_" + binding["binding_id"][:24], func=embed,
    )
