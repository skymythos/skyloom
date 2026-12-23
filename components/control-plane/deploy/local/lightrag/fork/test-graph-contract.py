#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.10"
# dependencies = [
#   "fastapi>=0.115,<1",
#   "httpx>=0.27,<1",
#   "pyjwt>=2.8,<3",
# ]
# ///
"""LightRAG 图谱内部接口的可运行行为测试。"""

import hashlib
import importlib.util
import json
import os
import sys
import time
import types
from pathlib import Path

import jwt
from fastapi import FastAPI
from fastapi.testclient import TestClient


class FakeLightRAG:
    pass


def _load_overlay():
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
    sys.modules["lightrag.api"] = types.ModuleType("lightrag.api")
    utils = types.ModuleType("lightrag.api.utils_api")

    async def authorized():
        return None

    utils.get_combined_auth_dependency = lambda _: authorized
    sys.modules["lightrag.api.utils_api"] = utils
    base = types.ModuleType("lightrag.base")
    base.QueryParam = lambda **values: values
    sys.modules["lightrag.base"] = base
    constants = types.ModuleType("lightrag.constants")
    constants.GRAPH_FIELD_SEP = "<SEP>"
    sys.modules["lightrag.constants"] = constants
    overlay = Path(__file__).parent / "overlay/lightrag/api/fusion_internal.py"
    spec = importlib.util.spec_from_file_location("fusion_internal_graph_test", overlay)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


def _node(node_id, source_id, *, label=None, truncate="", description="description"):
    return types.SimpleNamespace(
        id=node_id,
        labels=[label or node_id],
        properties={
            "entity_type": "concept",
            "description": description,
            "source_id": source_id,
            "truncate": truncate,
        },
    )


def _edge(edge_id, source, target, source_id, *, weight=1.0):
    return types.SimpleNamespace(
        id=edge_id,
        type="DIRECTED",
        source=source,
        target=target,
        properties={
            "keywords": "depends on",
            "description": "relation description",
            "weight": weight,
            "source_id": source_id,
            "truncate": "",
        },
    )


class FakeChunks:
    def __init__(self, records):
        self.records = records
        self.requests = []

    async def get_by_ids(self, ids):
        self.requests.append(list(ids))
        return [self.records.get(chunk_id) for chunk_id in ids]


class FakeRAG:
    def __init__(self, graph, records):
        self.graph = graph
        self.text_chunks = FakeChunks(records)
        self.calls = []

    async def get_knowledge_graph(self, **values):
        self.calls.append(values)
        if isinstance(self.graph, Exception):
            raise self.graph
        return self.graph


class FakeConnection:
    def __init__(self, rows):
        self.rows = rows

    async def fetch(self, query, namespace):
        assert "state='ready'" in query
        assert namespace == "kb_550e8400e29b41d4a716446655440000"
        return self.rows

    async def close(self):
        return None


SIGNING_KEY = "test-key-must-be-at-least-thirty-two-bytes"
PATH = "/internal/fusion/v1/graph"


def _signed_headers(body, request_id, **claim_overrides):
    claims = {
        "iss": "fusion",
        "aud": "lightrag-internal",
        "org_id": "org_123",
        "namespace": "kb_550e8400e29b41d4a716446655440000",
        "knowledge_base_id": "550e8400e29b41d4a716446655440000",
        "scope": "workspace",
        "owner_id": "usr_123",
        "workspace_id": "ws_123",
        "request_id": request_id,
        "exp": int(time.time()) + 60,
        "method": "POST",
        "path": PATH,
        "body_sha256": hashlib.sha256(body).hexdigest(),
    }
    claims.update(claim_overrides)
    return {
        "content-type": "application/json",
        "x-fusion-namespace-assertion": jwt.encode(claims, SIGNING_KEY, algorithm="HS256"),
    }


def _post(client, payload, request_id, **claim_overrides):
    body = json.dumps(payload, separators=(",", ":")).encode()
    return client.post(PATH, content=body, headers=_signed_headers(body, request_id, **claim_overrides))


def main():
    os.environ.update(FUSION_NAMESPACE_ASSERTION_KEY=SIGNING_KEY, FUSION_ORG_ID="org_123")
    module = _load_overlay()
    ready_rows = [
        {
            "document_id": "doc_a",
            "version_id": "ver_a",
            "build_id": "doc-doc_a-ver_a",
            "source_object_key": "org/org_123/knowledge/private-a.md",
        },
        {
            "document_id": "doc_b",
            "version_id": "ver_b",
            "build_id": "doc-doc_b-ver_b",
            "source_object_key": "org/org_123/knowledge/private-b.md",
        },
    ]
    records = {
        "chunk-a": {
            "id": "chunk-a",
            "full_doc_id": "doc-doc_a-ver_a",
            "file_path": "org/org_123/knowledge/private-a.md",
            "content": "甲" * 6_000,
        },
        "chunk-b": {
            "id": "chunk-b",
            "full_doc_id": "doc-doc_b-ver_b",
            "file_path": "org/org_123/knowledge/private-b.md",
            "content": "ready b",
        },
        "chunk-stale": {
            "id": "chunk-stale",
            "full_doc_id": "doc-doc_a-old",
            "file_path": "org/org_123/knowledge/private-old.md",
            "content": "must not escape",
        },
    }
    graph = types.SimpleNamespace(
        nodes=[
            _node("node-z", "chunk-a", label="Zulu"),
            _node("node-a", "chunk-b", label="Alpha"),
            _node("node-mixed", "chunk-a<SEP>chunk-stale"),
            _node("node-inactive", "chunk-stale"),
            _node("node-capped", "chunk-a", truncate="KEEP Old", description="mixed summary"),
        ],
        edges=[
            _edge("edge-valid", "node-z", "node-a", "chunk-a"),
            _edge("edge-dangling", "node-z", "node-mixed", "chunk-a<SEP>chunk-stale"),
            _edge("edge-stale", "node-z", "node-a", "chunk-stale"),
        ],
        is_truncated=False,
    )
    rag = FakeRAG(graph, records)

    async def rag_for(_, namespace):
        assert namespace == "kb_550e8400e29b41d4a716446655440000"
        return rag

    async def metadata_connection():
        return FakeConnection(ready_rows)

    module._rag_for = rag_for
    module._metadata_connection = metadata_connection
    app = FastAPI()
    app.include_router(module.create_fusion_internal_router(FakeLightRAG(), None))
    client = TestClient(app)

    response = _post(client, {}, "graph-defaults")
    assert response.status_code == 200, response.text
    result = response.json()
    assert rag.calls[-1] == {"node_label": "*", "max_depth": 2, "max_nodes": 100}
    assert [node["id"] for node in result["nodes"]] == ["node-a", "node-mixed", "node-z"]
    assert [node["label"] for node in result["nodes"]] == ["Alpha", "node-mixed", "Zulu"]
    assert [edge["id"] for edge in result["edges"]] == ["edge-dangling", "edge-valid"]
    assert result["is_truncated"] is True
    assert set(result["nodes"][0]) == {"id", "label", "entity_type", "description", "sources"}
    assert set(result["edges"][0]) == {"id", "source", "target", "label", "description", "weight", "sources"}
    all_sources = [source for node in result["nodes"] for source in node["sources"]]
    assert all(set(source) == {"document_id", "version_id", "chunk_id", "content"} for source in all_sources)
    mixed = next(node for node in result["nodes"] if node["id"] == "node-mixed")
    assert [source["chunk_id"] for source in mixed["sources"]] == ["chunk-a"]
    assert mixed["entity_type"] == ""
    assert mixed["description"] == ""
    mixed_edge = next(edge for edge in result["edges"] if edge["id"] == "edge-dangling")
    assert [source["chunk_id"] for source in mixed_edge["sources"]] == ["chunk-a"]
    assert mixed_edge["label"] == ""
    assert mixed_edge["description"] == ""
    assert mixed_edge["weight"] == 0.0
    assert max(len(source["content"].encode("utf-8")) for source in all_sources) <= 16_384
    assert "private-a.md" not in response.text and "must not escape" not in response.text

    for index, payload in enumerate(
        [
            {"max_depth": 0},
            {"max_depth": 4},
            {"max_nodes": 0},
            {"max_nodes": 201},
            {"label": ""},
            {"unknown": True},
        ]
    ):
        assert _post(client, payload, f"invalid-{index}").status_code == 422

    forged = _post(
        client,
        {},
        "forged-namespace",
        namespace="kb_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    )
    assert forged.status_code == 403

    bounded = _post(client, {"max_nodes": 1}, "bounded")
    assert bounded.status_code == 200
    assert [node["id"] for node in bounded.json()["nodes"]] == ["node-a"]
    assert bounded.json()["edges"] == []
    assert bounded.json()["is_truncated"] is True

    module._GRAPH_MAX_EDGES = 2
    rag.text_chunks.requests.clear()
    rag.graph = types.SimpleNamespace(
        nodes=[_node("node-a", "chunk-a"), _node("node-b", "chunk-b")],
        edges=[
            _edge("edge-a", "node-a", "node-b", "chunk-a"),
            _edge("edge-b", "node-a", "node-b", "chunk-b"),
            _edge("edge-z", "node-a", "node-b", "chunk-never-load"),
        ],
        is_truncated=False,
    )
    edge_bounded = _post(client, {"max_nodes": 2}, "edge-bound")
    assert edge_bounded.status_code == 200
    assert [edge["id"] for edge in edge_bounded.json()["edges"]] == ["edge-a", "edge-b"]
    assert edge_bounded.json()["is_truncated"] is True
    assert "chunk-never-load" not in {
        chunk_id for request in rag.text_chunks.requests for chunk_id in request
    }
    module._GRAPH_MAX_EDGES = 2_000

    rag.graph = types.SimpleNamespace(
        nodes=[_node("too-many-sources", "<SEP>".join(["chunk-a"] * 17))],
        edges=[],
        is_truncated=False,
    )
    too_many_sources = _post(client, {}, "source-bound")
    assert too_many_sources.status_code == 200
    assert too_many_sources.json() == {"nodes": [], "edges": [], "is_truncated": True}

    module._GRAPH_RESPONSE_MAX_BYTES = 700
    rag.graph = types.SimpleNamespace(
        nodes=[
            _node("budget-a", "chunk-b", description="a" * 300),
            _node("budget-b", "chunk-b", description="b" * 300),
            _node("budget-c", "chunk-b", description="c" * 300),
        ],
        edges=[],
        is_truncated=False,
    )
    budgeted = _post(client, {"max_nodes": 3}, "response-budget")
    assert budgeted.status_code == 200
    assert 0 < len(budgeted.json()["nodes"]) < 3
    assert budgeted.json()["is_truncated"] is True
    assert len(budgeted.content) <= module._GRAPH_RESPONSE_MAX_BYTES

    rag.graph = RuntimeError("provider secret must stay private")
    failed = _post(client, {}, "upstream-failure")
    assert failed.status_code == 502
    assert failed.json() == {"detail": "knowledge graph could not be read"}
    assert "provider secret" not in failed.text
    print("LightRAG 图谱内部接口行为测试通过")


if __name__ == "__main__":
    main()
