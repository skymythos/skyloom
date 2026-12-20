#!/usr/bin/env python3
"""验证镜像已安装的 namespace embedding 协议，不访问数据库或模型服务。

仓库根目录运行（不把 overlay 或仓库源码挂到 Python 搜索路径）：
  docker run --rm -i --entrypoint python IMAGE - < deploy/images/smoke-lightrag-image.py
  kubectl exec -i -n NAMESPACE POD -c CONTAINER -- /app/.venv/bin/python - \
    < deploy/images/smoke-lightrag-image.py
也可只挂载本脚本并用镜像 Python 执行。PASS/退出 0 表示协议匹配；
FAIL/退出 1 表示缺模块、加载了源码或协议不匹配。鉴权、DB、索引不在验收范围。
"""

import asyncio
from contextlib import nullcontext
import importlib
import json
import os
from pathlib import Path
import sys
import sysconfig
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch


NAMESPACE = "kb_550e8400e29b41d4a716446655440000"
BINDING = {"model": "fusion-kb:" + NAMESPACE, "dimension": 1024, "binding_id": "a" * 64}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def installed_modules():
    # 镜像 WORKDIR=/app 可能含另一份 lightrag；只接受解释器安装目录中的包。
    roots = list(dict.fromkeys(Path(sysconfig.get_path(key)).resolve()
                               for key in ("purelib", "platlib")))
    sys.path[:0] = [str(root) for root in roots]
    modules = []
    for name in ("lightrag", "lightrag.api.fusion_internal", "lightrag.api.fusion_embedding"):
        module = importlib.import_module(name)
        origin = Path(module.__file__).resolve()
        require(any(root in origin.parents for root in roots),
                f"{name} is not installed in this interpreter: {origin}")
        print(f"installed {name}: {origin}", flush=True)
        modules.append(module)
    return modules[1:]


async def put_namespace(app, payload):
    messages = []

    async def receive():
        return {"type": "http.request", "body": json.dumps(payload).encode(), "more_body": False}

    async def send(message):
        messages.append(message)

    await app({
        "type": "http", "asgi": {"version": "3.0"}, "http_version": "1.1",
        "method": "PUT", "scheme": "http", "query_string": b"",
        "path": "/internal/fusion/v1/namespaces/" + NAMESPACE,
        "headers": [(b"content-type", b"application/json")],
        "server": ("smoke.invalid", 80), "client": ("127.0.0.1", 1),
    }, receive, send)
    status = next(message["status"] for message in messages if message["type"] == "http.response.start")
    body = b"".join(message.get("body", b"") for message in messages
                    if message["type"] == "http.response.body")
    require(status == 200, f"namespace PUT returned HTTP {status}: {body!r}")
    return json.loads(body)


async def check_namespace(internal, embedding):
    from fastapi import FastAPI

    base = object()
    router = internal.create_fusion_internal_router(base, None)
    routes = [route for route in router.routes
              if route.path == "/internal/fusion/v1/namespaces/{namespace}" and "PUT" in route.methods]
    require(len(routes) == 1, "namespace PUT route missing or duplicated")
    claims = {"namespace": NAMESPACE, "knowledge_base_id": "image-protocol-smoke",
              "scope": "self", "owner_id": "smoke-owner", "workspace_id": None}
    app = FastAPI()
    app.include_router(router)

    async def assertion():
        return dict(claims)

    dependency = next(item.call for item in routes[0].dependant.dependencies if item.name == "assertion")
    app.dependency_overrides[dependency] = assertion
    # 执行真实 freeze_binding，仅将持久化连接换成内存回执。
    connection = SimpleNamespace(
        transaction=lambda: nullcontext(),
        fetchval=AsyncMock(side_effect=[None, False, json.dumps(BINDING)]),
        execute=AsyncMock(), close=AsyncMock(),
    )
    connect = AsyncMock(return_value=connection)
    rag = AsyncMock(return_value=base)
    freeze = AsyncMock(wraps=embedding.freeze_binding)
    payload = {key: value for key, value in claims.items() if key != "namespace"}
    payload["embedding"] = dict(BINDING)
    with patch.object(internal, "_metadata_connection", connect), \
            patch.object(internal, "_rag_for", rag), \
            patch.object(embedding, "freeze_binding", freeze), \
            patch.dict(os.environ, {"LLM_BINDING_HOST": "http://smoke.invalid",
                                    "LLM_BINDING_API_KEY": "smoke-only"}):
        result = await put_namespace(app, payload)
    freeze.assert_awaited_once_with(connect, NAMESPACE, BINDING)
    connect.assert_awaited_once_with()
    connection.close.assert_awaited_once_with()
    rag.assert_awaited_once_with(base, NAMESPACE)
    require(result.get("namespace") == NAMESPACE and result.get("status") == "ready",
            "namespace/status acknowledgement mismatch")
    require(result.get("embedding") == BINDING,
            f"embedding acknowledgement mismatch: {result.get('embedding')!r}")
    print("PASS: installed namespace PUT accepts embedding, freezes binding and returns "
          "exact model/dimension/binding_id", flush=True)


def main():
    try:
        internal, embedding = installed_modules()
        asyncio.run(check_namespace(internal, embedding))
    except Exception as error:
        print(f"FAIL: LightRAG image protocol smoke: {type(error).__name__}: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
