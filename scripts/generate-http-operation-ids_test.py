"""确保 OpenAPI 非 GET/POST 操作也进入后端遥测 ID 表。"""

import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location("operation_ids", Path(__file__).with_name("generate-http-operation-ids.py"))
GENERATOR = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(GENERATOR)


class OperationIDGeneratorTest(unittest.TestCase):
    def test_all_openapi_http_methods_and_distinct_paths(self):
        methods = ["get", "post", "put", "patch", "delete", "head", "options", "trace"]
        source = "paths:\n  /api/v1/memory:\n" + "".join(
            f"    {method}:\n      operationId: memory{method.title()}\n" for method in methods)
        source += "  /api/v1/consent:\n    put:\n      operationId: consentSave\n"
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "openapi.yaml"
            path.write_text(source)
            with patch.object(GENERATOR, "SOURCE", path):
                result = GENERATOR.operations()
        expected = [(method.upper(), "/api/v1/memory", f"memory{method.title()}") for method in methods]
        self.assertEqual(result, sorted(expected + [("PUT", "/api/v1/consent", "consentSave")]))

    def test_generation_contains_method_specific_lookup_keys(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "operation_ids.gen.go"
            with patch.object(GENERATOR, "OUTPUT", path), patch.object(GENERATOR, "operations", return_value=[
                    ("PUT", "/api/v1/memory", "memoryPut"), ("DELETE", "/api/v1/memory", "memoryDelete")]):
                GENERATOR.main()
            generated = path.read_text()
            self.assertEqual(subprocess.check_output(["gofmt", "-l", str(path)], text=True), "")
        self.assertRegex(generated, r'"PUT /api/v1/memory":\s+"memoryPut"')
        self.assertRegex(generated, r'"DELETE /api/v1/memory":\s+"memoryDelete"')
        self.assertIn("DO NOT EDIT", generated)


if __name__ == "__main__":
    unittest.main()
