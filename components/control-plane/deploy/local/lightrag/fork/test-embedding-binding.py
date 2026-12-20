#!/usr/bin/env python3
"""Verify immutable embedding bindings using the pinned LightRAG runtime API."""

import asyncio
import importlib.util
import json
import os
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from types import SimpleNamespace

from fastapi import HTTPException


path = Path(__file__).parent / "overlay/lightrag/api/fusion_embedding.py"
spec = importlib.util.spec_from_file_location("fusion_embedding_test", path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class Transaction:
    async def __aenter__(self):
        return self

    async def __aexit__(self, *_args):
        return None


class Metadata:
    def __init__(self):
        self.bindings = {}
        self.indexed = set()

    def transaction(self):
        return Transaction()

    async def fetchval(self, query, namespace):
        if "EXISTS" in query:
            return namespace in self.indexed
        return self.bindings.get(namespace)

    async def execute(self, _query, namespace, value):
        self.bindings.setdefault(namespace, value)

    async def close(self):
        return None


class Bridge(BaseHTTPRequestHandler):
    requests = []

    def do_POST(self):
        assert self.path == "/internal/lightrag/v1/embeddings"
        assert self.headers["Authorization"] == "Bearer bridge-test"
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.requests.append(payload)
        data = [{"index": index, "embedding": [1, 2, 3, 4]} for index in range(len(payload["input"]))]
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps({"data": data}).encode())

    def log_message(self, *_args):
        return None


async def main():
    server = ThreadingHTTPServer(("127.0.0.1", 0), Bridge)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    os.environ["LLM_BINDING_HOST"] = f"http://127.0.0.1:{server.server_port}/internal/lightrag/v1"
    os.environ["LLM_BINDING_API_KEY"] = "bridge-test"
    metadata = Metadata()

    async def connect():
        return metadata

    namespace = "kb_550e8400e29b41d4a716446655440000"
    binding = {"model": "fusion-kb:" + namespace, "dimension": 4, "binding_id": "a" * 64}
    await module.freeze_binding(connect, namespace, binding)
    await module.freeze_binding(connect, namespace, binding)
    recovered = await module.load_binding(connect, namespace)
    assert recovered == binding
    try:
        await module.freeze_binding(connect, namespace, {**binding, "dimension": 8})
        raise AssertionError("model binding changed without rebuilding")
    except HTTPException as error:
        assert error.status_code == 409
    legacy = "kb_550e8400e29b41d4a716446655440001"
    metadata.indexed.add(legacy)
    try:
        await module.freeze_binding(connect, legacy, {**binding, "model": "fusion-kb:" + legacy})
        raise AssertionError("existing index silently switched models")
    except HTTPException as error:
        assert error.status_code == 409
    function = module.embedding_function(recovered, SimpleNamespace(max_token_size=8000))
    vectors = await function(["private text"])
    assert vectors.shape == (1, 4)
    assert function.model_name == "fws_" + "a" * 24
    assert Bridge.requests == [{"model": binding["model"], "input": ["private text"]}]
    server.shutdown()
    print("PASS: immutable binding, legacy index rejection, runtime EmbeddingFunc, and scoped bridge")


if __name__ == "__main__":
    asyncio.run(main())
