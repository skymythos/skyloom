#!/usr/bin/env python3
"""本机回归：真实 FastAPI/Pydantic 和 overlay；仅缺失的镜像依赖用桩。

Python >=3.10，已安装 FastAPI/Pydantic v2 时运行：
python3 deploy/images/test-smoke-lightrag-image.py
这组测试不能代替在旧/新镜像内执行 smoke。
"""

import asyncio
import importlib.util
import io
from pathlib import Path
import sys
from types import ModuleType
import unittest
from unittest.mock import AsyncMock, patch

from fastapi import Depends  # 先加载真实 Pydantic/FastAPI。
from pydantic import BaseModel


ROOT = Path(__file__).resolve().parents[2]
OVERLAY = ROOT / "components/control-plane/deploy/local/lightrag/fork/overlay/lightrag/api"


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    sys.modules[name] = module
    spec.loader.exec_module(module)
    return module


SMOKE = load("lightrag_image_smoke", Path(__file__).with_name("smoke-lightrag-image.py"))


def overlay_modules():
    # 不替换真实 FastAPI/Pydantic，也不把这套桩带入镜像 smoke。
    attributes = {
        "aioboto3": {}, "asyncpg": {"Connection": object}, "jwt": {},
        "pypdf": {"PdfReader": object}, "lightrag": {"LightRAG": object},
        "lightrag.api": {}, "lightrag.base": {"QueryParam": object},
        "lightrag.constants": {"GRAPH_FIELD_SEP": "<SEP>"},
        "lightrag.api.utils_api": {"get_combined_auth_dependency": lambda _: lambda: None},
    }
    modules = {}
    for name, values in attributes.items():
        modules[name] = ModuleType(name)
        modules[name].__dict__.update(values)
    embedding = load("lightrag.api.fusion_embedding", OVERLAY / "fusion_embedding.py")
    modules[embedding.__name__] = embedding
    with patch.dict(sys.modules, modules):
        internal = load("fusion_internal_smoke_test", OVERLAY / "fusion_internal.py")
    modules[internal.__name__] = internal
    return internal, embedding, modules


class SmokeTests(unittest.TestCase):
    def setUp(self):
        self.internal, self.embedding, self.modules = overlay_modules()
        self.addCleanup(patch.stopall)
        patch.dict(sys.modules, self.modules).start()
        patch("sys.stdout", new_callable=io.StringIO).start()

    def run_smoke(self):
        asyncio.run(SMOKE.check_namespace(self.internal, self.embedding))

    def mutate_route(self, mutate):
        original = self.internal.create_fusion_internal_router

        def factory(*args):
            router = original(*args)
            endpoint = next(route.endpoint for route in router.routes if "PUT" in route.methods)
            router.routes.clear()

            async def changed(namespace: str, payload: self.internal.EnsureNamespace,
                              assertion=Depends(lambda: None)):
                result = await endpoint(namespace, payload, assertion)
                result["embedding"] = dict(result["embedding"])
                return mutate(result)

            router.put("/namespaces/{namespace}")(changed)
            return router

        patch.object(self.internal, "create_fusion_internal_router", factory).start()

    def test_current_overlay_passes(self):
        with patch.object(SMOKE, "installed_modules", return_value=(self.internal, self.embedding)):
            self.assertEqual(SMOKE.main(), 0)

    def test_installed_module_paths_are_reported(self):
        root = Path(SMOKE.sysconfig.get_path("purelib")).resolve()
        modules = []
        for name in ("lightrag", "lightrag.api.fusion_internal", "lightrag.api.fusion_embedding"):
            module = ModuleType(name)
            module.__file__ = str(root / (name.replace(".", "/") + ".py"))
            modules.append(module)
        with patch.object(SMOKE.importlib, "import_module", side_effect=modules):
            self.assertEqual(SMOKE.installed_modules(), modules[1:])

    def test_http_validation_failure_is_rejected(self):
        with patch.dict(SMOKE.BINDING, dimension=0):
            with self.assertRaisesRegex(RuntimeError, "HTTP 422"):
                self.run_smoke()

    def test_original_missing_embedding_field_is_rejected(self):
        class LegacyPayload(BaseModel):
            knowledge_base_id: str
            scope: str
            owner_id: str
            workspace_id: str | None = None

        original = self.internal.create_fusion_internal_router

        def legacy(*args):
            router = original(*args)
            router.routes.clear()

            async def ensure(namespace: str, payload: LegacyPayload,
                             assertion=Depends(lambda: None)):
                await self.internal._rag_for(args[0], namespace)
                return {"namespace": namespace, "status": "ready"}

            router.put("/namespaces/{namespace}")(ensure)
            return router

        patch.object(self.internal, "create_fusion_internal_router", legacy).start()
        with self.assertRaises(AssertionError):
            self.run_smoke()

    def test_missing_or_changed_acknowledgement_is_rejected(self):
        original = self.internal.create_fusion_internal_router
        for field in (None, "model", "dimension", "binding_id"):
            with self.subTest(field=field):
                self.internal.create_fusion_internal_router = original

                def mutate(result):
                    if field is None:
                        result.pop("embedding")
                    else:
                        result["embedding"][field] = "wrong"
                    return result

                self.mutate_route(mutate)
                with self.assertRaisesRegex(RuntimeError, "embedding acknowledgement mismatch"):
                    self.run_smoke()

    def test_freeze_must_execute_real_persistence_path(self):
        patch.object(self.embedding, "freeze_binding", AsyncMock()).start()
        with self.assertRaises(AssertionError):
            self.run_smoke()

    def test_source_module_is_rejected(self):
        module = ModuleType("lightrag")
        module.__file__ = str(OVERLAY / "fusion_internal.py")
        with patch.object(SMOKE.importlib, "import_module", return_value=module):
            with self.assertRaisesRegex(RuntimeError, "is not installed"):
                SMOKE.installed_modules()

    def test_missing_installed_embedding_exits_nonzero(self):
        with patch.object(SMOKE, "installed_modules", side_effect=ModuleNotFoundError("fusion_embedding")), \
                patch("sys.stderr", new_callable=io.StringIO) as errors:
            self.assertEqual(SMOKE.main(), 1)
            self.assertIn("fusion_embedding", errors.getvalue())


if __name__ == "__main__":
    unittest.main()
