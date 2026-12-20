#!/usr/bin/env python3
"""Runtime 的可用性由注册目录决定，HTTP 合同不得维护另一份固定 CLI 名单。"""
from pathlib import Path
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]


def runtime_fields(value):
    if isinstance(value, dict):
        if value.get("name") == "runtimeId" and "schema" in value:
            yield value["schema"]
        for name, item in value.items():
            if name == "runtimeId" and isinstance(item, dict):
                yield item
            yield from runtime_fields(item)
    elif isinstance(value, list):
        for item in value:
            yield from runtime_fields(item)


class RuntimeContractTest(unittest.TestCase):
    def test_runtime_ids_follow_the_runtime_catalog(self):
        count = 0
        for name in ["schemas/task-runtime.yaml", "schemas/project-thread-workbench.yaml", "paths/task-runtime.yaml"]:
            document = yaml.safe_load((ROOT / "api/openapi" / name).read_text())
            for index, field in enumerate(runtime_fields(document)):
                with self.subTest(source=name, field=index):
                    self.assertEqual(field.get("type"), "string")
                    self.assertNotIn("enum", field, "DeepSeek and future catalog runtimes must not be rejected by a stale client enum")
                    self.assertGreaterEqual(field.get("minLength", 0), 1)
                count += 1
        self.assertGreaterEqual(count, 9)


if __name__ == "__main__":
    unittest.main()
