#!/usr/bin/env python3
"""scenarios_refs 的单元测试：纯函数，以及用假的控制面和假的 Marketplace 运行不需要模型的场景。"""

import io
import pathlib
import sys
import types
import unittest
import zipfile
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import client  # noqa: E402
import flows  # noqa: E402
import scenarios_refs as refs  # noqa: E402

ASSET = "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"
SKILL, MCP = f"skill/{ASSET}@1.0.0", f"mcp/{ASSET.replace('0b6f', '2d8b')}@0.4.1"
CLI_ANY, CLI_FOREIGN = f"cli/{ASSET.replace('0b6f', '1c7a')}@2.0.0", f"cli/{ASSET.replace('0b6f', '1c7a')}@2.0.1"


class FakeControlPlane:
    """按路径应答的假控制面：环境保存解析能力，发布按环境清单和 CLI 平台检查步骤。"""

    def __init__(self):
        self.environments = {}
        self.definitions = {}
        self.base_url = "http://cp"

    def request(self, method, path, body=None, query=None, idempotency_key=None):
        route = path.rsplit("/", 1)[-1] if "/cowork/" in path else path.split("/api/v1/environment-config")[-1]
        handler = {"/environments": self.list, "/environments/save": self.save_environment,
                   "/platform-values/save": lambda _: {}, "definition-save": self.save_definition,
                   "definition-publish": self.publish, "revision-get": self.revision}[route]
        return handler(body if body is not None else query)

    def list(self, _):
        return list(self.environments.values())

    def save_environment(self, body):
        value = body["environment"]
        current = self.environments.get(value.get("id"), {"id": f"env-{len(self.environments)}", "revision": 0})
        if body["expectedRevision"] != current["revision"]:
            raise client.APIError(409, {"code": "conflict"})
        entries = [{"ref": c["ref"], "kind": c["ref"].split("/")[0], "name": "asset", "digest": "a" * 64,
                    **({"platform": "any" if c["ref"] == CLI_ANY else "windows/amd64"} if c["ref"].startswith("cli/") else {})}
                   for c in value.get("capabilities") or []]
        saved = {**current, "name": value["name"], "description": value["description"], "capabilities": entries,
                 "revision": current["revision"] + 1}
        self.environments[saved["id"]] = saved
        return saved

    def save_definition(self, body):
        self.definitions[body["definition"]["id"]] = body["definition"]
        return {"revision": body["expectedRevision"] + 1}

    def publish(self, body):
        definition = self.definitions[body["definitionId"]]
        listed = {c["ref"]: c for c in self.environments[definition["environmentId"]]["capabilities"]}
        for node in definition["workGraph"]["workNodes"]:
            for ref in node.get("capabilities") or []:
                if ref not in listed:
                    raise client.APIError(400, {"code": refs.NOT_IN_ENVIRONMENT, "data": {"nodeId": node["id"], "detail": ref}})
                if listed[ref].get("platform") == "windows/amd64":
                    raise client.APIError(400, {"code": refs.PLATFORM_MISMATCH, "data": {"nodeId": node["id"], "detail": ref + " requires windows/amd64"}})
        return {"definition": {"revision": body["expectedRevision"]}}

    def revision(self, query):
        definition = self.definitions[query["definitionId"]]
        listed = {c["ref"]: c for c in self.environments[definition["environmentId"]]["capabilities"]}
        locks = [{"kind": ref.split("/")[0], "ref": ref, "sha256": listed[ref]["digest"]}
                 for node in definition["workGraph"]["workNodes"] for ref in node.get("capabilities") or []]
        return {"capabilities": locks}


def manifest(data, name):
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        return archive.read(name).decode()


def fake_marketplace():
    module = types.ModuleType("marketplace")
    module.publish_skill = lambda api, workspace, data: SKILL
    module.publish_cli = lambda api, workspace, data: CLI_ANY if "platform: any" in manifest(data, "CLI.md") else CLI_FOREIGN
    module.publish_mcp = lambda api, workspace, url, headers=None: MCP
    return module


class PureHelpersTest(unittest.TestCase):
    def test_entries_and_refs(self):
        self.assertEqual(refs.capability_entries([SKILL, MCP]), [{"ref": SKILL}, {"ref": MCP}])
        self.assertEqual(refs.refs_of({"capabilities": [{"ref": SKILL}]}), [SKILL])
        self.assertEqual(refs.refs_of({}), [])
        step = {"id": "a"}
        self.assertEqual(refs.with_capabilities(step, (SKILL,)), {"id": "a", "capabilities": [SKILL]})
        self.assertNotIn("capabilities", step)

    def test_lock_of(self):
        revision = {"capabilities": [{"ref": SKILL, "sha256": "a" * 64}]}
        self.assertEqual(refs.lock_of(revision, SKILL)["sha256"], "a" * 64)
        self.assertIsNone(refs.lock_of(revision, MCP))

    def test_entry_problems(self):
        good = {"capabilities": [{"ref": CLI_ANY, "kind": "cli", "name": "count", "digest": "a" * 64, "platform": "any"}]}
        self.assertEqual(refs.entry_problems(good, [CLI_ANY]), [])
        bad = {"capabilities": [{"ref": CLI_ANY, "kind": "cli", "name": "", "digest": "x"}]}
        self.assertEqual(len(refs.entry_problems(bad, [SKILL])), 3)

    def test_refusal_problems(self):
        body = {"code": refs.NOT_IN_ENVIRONMENT, "data": {"nodeId": "a"}}
        self.assertEqual(refs.refusal_problems(body, refs.NOT_IN_ENVIRONMENT, "a"), [])
        self.assertEqual(len(refs.refusal_problems({}, refs.NOT_IN_ENVIRONMENT, "a")), 2)

    def test_skill_v2_changes_version_and_marker(self):
        data = refs.skill_v2()
        self.assertIn("version: 1.0.1", manifest(data, "SKILL.md"))
        self.assertIn(refs.SKILL_V2_MARK, manifest(data, "scripts/mark.sh"))


class ScenarioTest(unittest.TestCase):
    """不需要模型的场景用假的控制面运行，检查请求的形状和断言。"""

    def setUp(self):
        self.api = FakeControlPlane()
        self.ctx = flows.Context(self.api, None, "w", "u", "env-a", "env-b", kubectl=lambda *a, **k: None)
        patches = [mock.patch.dict(sys.modules, {"marketplace": fake_marketplace()}),
                   mock.patch.object(refs.capabilities, "ensure_mcp_server", return_value="http://mcp")]
        for patch in patches:
            patch.start()
            self.addCleanup(patch.stop)

    def test_environment_list(self):
        self.assertEqual(refs.environment_list(self.ctx), [])
        (environment,) = self.api.environments.values()
        self.assertEqual((refs.refs_of(environment), environment["revision"]), ([SKILL], 3))

    def test_step_selects_mcp(self):
        self.assertEqual(refs.step_selects_mcp(self.ctx), [])

    def test_not_in_environment(self):
        self.assertEqual(refs.not_in_environment(self.ctx), [])

    def test_platform_mismatch(self):
        self.assertEqual(refs.platform_mismatch(self.ctx), [])

    def test_publish_refused_needs_a_refusal(self):
        value = refs.capability_flow(self.ctx, "x", refs.new_environment(self.ctx, "x", [SKILL])["id"], [SKILL])
        with self.assertRaises(flows.Failed):
            refs.publish_refused(self.ctx, value)

    def test_scenarios_are_registered(self):
        self.assertEqual(len({name for name, _ in refs.SCENARIOS}), 6)
        self.assertTrue(all(name.startswith("refs-") for name, _ in refs.SCENARIOS))


if __name__ == "__main__":
    unittest.main()
