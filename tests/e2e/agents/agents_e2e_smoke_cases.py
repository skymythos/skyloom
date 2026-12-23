"""smoke.py 的模型准入检查和探针输入的离线用例。test-agents-e2e-helpers.py 导入后一起运行。"""
import io
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest
import unittest.mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import acp_probe  # noqa: E402
import client  # noqa: E402
import smoke  # noqa: E402

PROBE = pathlib.Path(__file__).resolve().parent / "agents_e2e/acp_probe.py"
API_KEY = "test-apigo-key-DO-NOT-LEAK-0123456789"


class FakeAdmissionAPI:
    """只回答网关和平台凭据查询；记录全部请求，测试据此确认检查不写入配置。"""

    def __init__(self, gateway=None, credentials=None):
        self.gateway, self.credentials, self.calls = gateway, credentials or [], []

    def request(self, method, path, body=None, query=None):
        self.calls.append((method, path))
        if path == "/api/v1/llm-gateway/get":
            if self.gateway is None:
                raise client.APIError(404, {"code": "not_found"})
            return self.gateway
        if path == "/api/v1/platform-llm-credential/status":
            return self.credentials
        raise AssertionError(f"unexpected request {method} {path}")


def full_gateway():
    return {"id": "apigo", "models": [{"logicalName": m["name"]} for m in smoke.CATALOG["models"]]}


class ModelAdmissionTest(unittest.TestCase):
    def test_passes_with_gateway_and_platform_credential(self):
        api = FakeAdmissionAPI(full_gateway(), [{"gatewayId": "apigo", "configured": True, "revision": 2}])
        smoke.ensure_model_admission(api)
        self.assertEqual({method for method, _ in api.calls}, {"GET"})
        self.assertNotIn("/api/v1/user-llm-credential/set", [path for _, path in api.calls])

    def test_reports_each_missing_setup_step(self):
        partial = {"models": full_gateway()["models"][:1]}
        cases = [(FakeAdmissionAPI(), "不存在"), (FakeAdmissionAPI(partial), "缺少模型"),
                 (FakeAdmissionAPI(full_gateway(), [{"gatewayId": "apigo", "configured": False}]), "没有平台凭据"),
                 (FakeAdmissionAPI(full_gateway(), [{"gatewayId": "other", "configured": True}]), "没有平台凭据")]
        for api, message in cases:
            with self.subTest(message=message):
                with self.assertRaises(smoke.SetupError) as raised:
                    smoke.ensure_model_admission(api)
                self.assertIn(message, str(raised.exception))
                self.assertIn("deploy-agents-e2e.sh", str(raised.exception))

    def test_other_gateway_errors_propagate(self):
        api = FakeAdmissionAPI()
        api.request = unittest.mock.Mock(side_effect=client.APIError(500, {"code": "internal"}))
        with self.assertRaises(client.APIError):
            smoke.ensure_model_admission(api)


class ProbeInputTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.temp = pathlib.Path(directory.name)
        (self.temp / ".config" / "fusion").mkdir(parents=True, exist_ok=True)
        self.key = self.temp / ".config" / "fusion" / "llm-api-key"
        self.key.write_text(API_KEY + "\n")

    def test_model_reads_trimmed_key_and_runtime_base_url(self):
        claude = smoke.probe_model(key_file=str(self.key))
        self.assertEqual(claude, {"modelId": "claude-sonnet-5", "baseUrl": "https://api.apigo.ai", "secret": API_KEY})
        openai = smoke.probe_model("apigo::gpt-5.6-luna", key_file=str(self.key))
        self.assertEqual(openai["baseUrl"], "https://api.apigo.ai/v1")
        with unittest.mock.patch.object(pathlib.Path, "home", return_value=self.temp):
            self.assertEqual(smoke.probe_model()["secret"], API_KEY)

    def test_model_requires_key_file(self):
        with unittest.mock.patch.object(pathlib.Path, "home", return_value=self.temp / "missing-home"):
            with self.assertRaises(smoke.SetupError):
                smoke.probe_model()
        empty = self.temp / "empty"
        empty.write_text("\n")
        with self.assertRaises(smoke.SetupError):
            smoke.probe_model(key_file=str(empty))

    def test_run_probe_keeps_key_out_of_argv(self):
        result = subprocess.CompletedProcess([], 0, stdout='{"stopReason": "end_turn"}')
        with unittest.mock.patch.object(pathlib.Path, "home", return_value=self.temp), \
                unittest.mock.patch.object(smoke, "runner_image", return_value="fusion-runtime:test"), \
                unittest.mock.patch.object(smoke, "kubectl", return_value=result) as kubectl:
            self.assertEqual(smoke.run_probe(), {"stopReason": "end_turn"})
        args, kwargs = kubectl.call_args
        self.assertNotIn(API_KEY, json.dumps(args))
        first, _, script = kwargs["input"].partition("\n")
        self.assertEqual(json.loads(first)["secret"], API_KEY)
        self.assertEqual(script, PROBE.read_text(encoding="utf-8"))
        self.assertEqual(args[args.index("-c") + 1:], (smoke.PROBE_BOOTSTRAP, smoke.MODEL_REF))

    def test_bootstrap_hands_first_line_to_probe(self):
        model = {"modelId": "m", "baseUrl": "https://example.test", "secret": "s"}
        script = "print(json.dumps(load_model()))\n"
        source = PROBE.read_text(encoding="utf-8").replace('if __name__ == "__main__":\n    main()\n', script)
        result = subprocess.run([sys.executable, "-c", smoke.PROBE_BOOTSTRAP, "apigo::m"], capture_output=True, text=True,
                                input=smoke.probe_input(source, model), timeout=30, check=True)
        self.assertEqual(json.loads(result.stdout), model)


class ProbeModelTest(unittest.TestCase):
    def test_reads_first_stdin_line_and_validates_fields(self):
        model = {"modelId": "m", "baseUrl": "https://example.test", "secret": "s"}
        self.assertEqual(acp_probe.load_model(io.StringIO(json.dumps(model) + "\nrest")), model)
        with self.assertRaises(ValueError):
            acp_probe.load_model(io.StringIO(json.dumps({"modelId": "m"}) + "\n"))


class PlatformChecksTest(unittest.TestCase):
    def api(self, models):
        api = unittest.mock.Mock()
        api.request.return_value = models
        return api

    def test_passes_with_gateway_models_and_platform_binding(self):
        listed = [{"key": f"apigo::{m['name']}"} for m in smoke.CATALOG["models"]]
        run = {"models": [{"ref": smoke.MODEL_REF, "credentialSource": "platform", "credentialRevision": 2}]}
        checks = smoke.platform_checks(self.api(listed), "ws", run)
        self.assertTrue(all(passed for _, passed, _ in checks), checks)

    def test_fails_without_models_or_with_leaked_fields(self):
        run = {"models": [{"ref": smoke.MODEL_REF, "credentialSource": "platform", "credentialRevision": 2, "secret": "x"}]}
        listed, bound = smoke.platform_checks(self.api([]), "ws", run)
        self.assertFalse(listed[1])
        self.assertFalse(bound[1])
        self.assertIn("secret", bound[2])
