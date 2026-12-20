#!/usr/bin/env python3
"""Dependency-light assertions for the Fusion LightRAG fork overlay."""

import asyncio
import hashlib
import importlib.util
import os
import sys
import time
import types
from pathlib import Path

import jwt
from starlette.requests import Request


class FakeLightRAG:
    pass


def _load_overlay():
    # FastAPI imports its Pydantic integration before this test swaps in a
    # minimal model shim.  The test exercises assertion logic only, so this
    # keeps it runnable with the host's Python 3.9 while the image uses the
    # upstream-required Python >=3.10 runtime.
    import fastapi  # noqa: F401

    pydantic = types.ModuleType("pydantic")
    pydantic.BaseModel = type("BaseModel", (), {})
    pydantic.ConfigDict = dict
    pydantic.Field = lambda default=None, **_: default
    sys.modules["pydantic"] = pydantic
    aioboto3 = types.ModuleType("aioboto3")
    aioboto3.Session = object
    sys.modules["aioboto3"] = aioboto3
    botocore = types.ModuleType("botocore")
    botocore_config = types.ModuleType("botocore.config")
    botocore_config.Config = lambda **kwargs: kwargs
    botocore.config = botocore_config
    sys.modules["botocore"] = botocore
    sys.modules["botocore.config"] = botocore_config
    asyncpg = types.ModuleType("asyncpg")
    asyncpg.Connection = object
    asyncpg.Record = dict
    sys.modules["asyncpg"] = asyncpg
    pypdf = types.ModuleType("pypdf")
    pypdf.PdfReader = object
    sys.modules["pypdf"] = pypdf
    lightrag = types.ModuleType("lightrag")
    lightrag.LightRAG = FakeLightRAG
    sys.modules["lightrag"] = lightrag
    api = types.ModuleType("lightrag.api")
    sys.modules["lightrag.api"] = api
    utils = types.ModuleType("lightrag.api.utils_api")
    utils.get_combined_auth_dependency = lambda _: None
    sys.modules["lightrag.api.utils_api"] = utils
    base = types.ModuleType("lightrag.base")
    base.QueryParam = object
    sys.modules["lightrag.base"] = base
    constants = types.ModuleType("lightrag.constants")
    constants.GRAPH_FIELD_SEP = "<SEP>"
    sys.modules["lightrag.constants"] = constants
    path = Path(__file__).parent / "overlay/lightrag/api/fusion_internal.py"
    spec = importlib.util.spec_from_file_location("fusion_internal", path)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


def _request(token: str, body: bytes = b"{}") -> Request:
    sent = False

    async def receive():
        nonlocal sent
        if sent:
            return {"type": "http.request", "body": b"", "more_body": False}
        sent = True
        return {"type": "http.request", "body": body, "more_body": False}

    return Request(
        {
            "type": "http",
            "method": "PUT",
            "path": "/internal/fusion/v1/namespaces/kb_550e8400e29b41d4a716446655440000",
            "headers": [(b"x-fusion-namespace-assertion", token.encode())],
            "query_string": b"",
            "scheme": "http",
            "server": ("testserver", 80),
            "client": ("testclient", 50000),
        },
        receive,
    )


async def main() -> None:
    signing_key = "test-key-must-be-at-least-thirty-two-bytes"
    os.environ.update(FUSION_NAMESPACE_ASSERTION_KEY=signing_key, FUSION_ORG_ID="org_123")
    module = _load_overlay()
    assert module._s3_client_config("https://oss-cn-beijing-internal.aliyuncs.com") == {"s3": {"addressing_style": "virtual"}}
    assert module._s3_client_config("oss-cn-beijing.aliyuncs.com") == {"s3": {"addressing_style": "virtual"}}
    assert module._s3_client_config("https://s3.ap-northeast-1.amazonaws.com") == {"s3": {"addressing_style": "virtual"}}
    assert module._s3_client_config("http://fusion-ministack.fusion.svc.cluster.local:4566") == {}
    assert module._may_promote_observed_build("indexing", "ready")
    for terminal in ("ready", "failed", "cancelled", "superseded", "deleted"):
        assert not module._may_promote_observed_build(terminal, "ready")
    overlay_source = (Path(__file__).parent / "overlay/lightrag/api/fusion_internal.py").read_text()
    assert '"error_code": error_code' in overlay_source
    assert '"idle_session_timeout": f"{idle_timeout_seconds}s"' in overlay_source
    assert 'FUSION_METADATA_IDLE_SESSION_TIMEOUT_SECONDS", "60"' in overlay_source
    assert "ORDER BY CASE WHEN state='failed' THEN 0 ELSE 1 END, created_at" in overlay_source
    assert overlay_source.count("newer.created_at > current.created_at") == 4
    assert "AND state IN ('queued','parsing','indexing','ready') RETURNING *" in overlay_source
    class StatusStore:
        def __init__(self, status):
            self.status = status

        async def get_by_id_strict(self, build_id):
            assert build_id in {"doc-a-version-a", "doc-doc-a-version-a"}
            return {"status": self.status, "error_msg": "secret upstream detail"}

    class InsertReturned:
        def __init__(self, status):
            self.doc_status = StatusStore(status)

        async def ainsert(self, *_args, **_kwargs):
            return "track-returned-before-terminal-status"

    failed_rag = InsertReturned("failed")
    await failed_rag.ainsert("body", ids="doc-a-version-a")
    assert await module._authoritative_build_state(failed_rag, "doc-a-version-a") == (
        "failed",
        "upstream_processing_failed",
        True,
    )
    queued_rag = InsertReturned("pending")
    await queued_rag.ainsert("body", ids="doc-a-version-a")
    assert await module._authoritative_build_state(queued_rag, "doc-a-version-a") == (
        "indexing",
        None,
        True,
    )
    class BrokenStatusStore:
        async def get_by_id_strict(self, _build_id):
            raise RuntimeError("storage unavailable")

    broken_rag = types.SimpleNamespace(doc_status=BrokenStatusStore())
    assert await module._authoritative_build_state(broken_rag, "doc-a-version-a") == (
        "unknown",
        None,
        False,
    )

    class Transaction:
        async def __aenter__(self):
            return self

        async def __aexit__(self, *_args):
            return False

    class Connection:
        def __init__(self):
            self.executed = []

        async def execute(self, query, *_args):
            self.executed.append((query, _args))

        async def fetchrow(self, query, *_args):
            self.executed.append((query, _args))
            return {"state": "indexing"}

        async def fetch(self, *_args):
            return []

        def transaction(self):
            return Transaction()

        async def close(self):
            pass

    connection = Connection()

    async def metadata_connection():
        return connection

    async def read_object(*_args):
        return b"body"

    async def extract_text(*_args):
        return "body"

    module._metadata_connection = metadata_connection
    module._read_object = read_object
    module._extract_text = extract_text
    payload = types.SimpleNamespace(
        version_id="version-a",
        source=types.SimpleNamespace(object_key="org/o/knowledge/a/v/source.md"),
    )
    await module._process_version(
        failed_rag, "kb_" + "a" * 32, "doc-a", payload, {"org_id": "o"}
    )
    writes = [(" ".join(query.split()), args) for query, args in connection.executed]
    assert any("SET state=$4" in query and args[3:5] == ("failed", "upstream_processing_failed") for query, args in writes), writes
    assert not any("SET state='ready'" in query for query, _args in writes)
    assert overlay_source.count("AND state IN ('queued','parsing','indexing')") >= 5
    rows = [
        {"build_id": "doc-a-version-a", "source_object_key": "org/o/knowledge/a/v/source.md"},
        {"build_id": "doc-b-version-b", "source_object_key": "org/o/knowledge/b/v/source.md"},
    ]
    assert module._ready_row_for_chunk({"chunk_id": "doc-b-version-b-chunk-000", "file_path": "org/o/knowledge/b/v/source.md"}, rows) is rows[1]
    assert module._ready_row_for_chunk({"chunk_id": "legacy", "full_doc_id": "doc-a-version-a", "file_path": "org/o/knowledge/a/v/source.md"}, rows) is rows[0]
    assert module._ready_row_for_chunk({"chunk_id": "missing", "file_path": "source.md"}, rows) is None
    body = b"{}"
    claims = {
        "iss": "fusion",
        "aud": "lightrag-internal",
        "org_id": "org_123",
        "namespace": "kb_550e8400e29b41d4a716446655440000",
        "knowledge_base_id": "550e8400e29b41d4a716446655440000",
        "scope": "workspace",
        "owner_id": "usr_123",
        "workspace_id": "ws_123",
        "request_id": "request-1",
        "exp": int(time.time()) + 60,
        "method": "PUT",
        "path": "/internal/fusion/v1/namespaces/kb_550e8400e29b41d4a716446655440000",
        "body_sha256": hashlib.sha256(body).hexdigest(),
    }
    token = jwt.encode(claims, signing_key, algorithm="HS256")
    assert (await module._assertion(_request(token, body)))["namespace"] == "kb_550e8400e29b41d4a716446655440000"
    try:
        await module._assertion(_request(token, body))
    except module.HTTPException as exc:
        assert exc.status_code == 409
    else:
        raise AssertionError("replayed assertion was accepted")
    print("overlay namespace assertion smoke passed")


if __name__ == "__main__":
    asyncio.run(main())
