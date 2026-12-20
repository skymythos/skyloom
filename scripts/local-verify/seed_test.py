#!/usr/bin/env python3
"""published_revision 不把已保存的草稿当成已发布。"""

import unittest
import os
import pathlib
import shlex
import subprocess
from unittest.mock import Mock, patch

import seed


class LocalStackMemoryConfigurationTest(unittest.TestCase):
    def test_current_memory_contract_replaces_legacy_storage_without_starting_services(self):
        script = pathlib.Path(__file__).with_name("stack.sh")
        env = {**os.environ, "FUSION_LOCAL_VERIFY_DIR": "/tmp/fusion-local-memory-contract",
               "FUSION_LOCAL_VERIFY_MEMORY_ENABLED": "true"}
        result = subprocess.run(["bash", str(script), "env"], env=env, text=True, capture_output=True, check=True)
        values = dict(shlex.split(line)[1].split("=", 1) for line in result.stdout.splitlines())
        self.assertEqual(values["FUSION_MEMORY_ENABLED"], "true")
        self.assertEqual(values["FUSION_DIAGNOSTIC_ROOT"], env["FUSION_LOCAL_VERIFY_DIR"] + "/diagnostics")
        self.assertFalse(any("MEM0" in key or "EVEROS" in key or key == "FUSION_MEMORY_ROOT" for key in values))


class ManagedAgentSeedTest(unittest.TestCase):
    def test_publishes_exact_version_and_reuses_it(self):
        agent = {"id": "agent-1", "model": "gateway::test-model"}
        api = Mock()
        api.send.side_effect = [[], agent, {"draftRevision": 3, "automationAvailable": True, "previewDigest": "digest"},
                                {"version": 4}]
        first = seed.ensure_managed_agent(api, "workspace", agent["model"])
        self.assertEqual(first, {"agentId": "agent-1", "version": 4})
        create = api.send.call_args_list[1].args[2]["agent"]
        self.assertEqual(create["model"], agent["model"])
        self.assertEqual(api.send.call_args.args[2], {
            "workspaceId": "workspace", "expectedDraftRevision": 3, "previewDigest": "digest"})
        api.send.reset_mock()
        api.send.side_effect = [[{**agent, "slug": create["slug"], "publishedVersion": 4}]]
        self.assertEqual(seed.ensure_managed_agent(api, "workspace", agent["model"]), first)
        api.send.assert_called_once_with("GET", "/api/v1/autopilot/agents", query={"workspaceId": "workspace"})

    def test_failed_publication_is_not_replaced_with_a_fake_reference(self):
        api = Mock()
        api.send.side_effect = [[], {"id": "agent-1", "model": seed.MODEL},
                                {"automationAvailable": False, "blockers": ["missing_model"]}]
        with self.assertRaisesRegex(RuntimeError, "missing_model"):
            seed.ensure_managed_agent(api, "workspace")
        self.assertTrue(api.send.call_args.args[1].endswith("/publish-preview"))

    def test_definition_uses_published_versions(self):
        ref = {"agentId": "agent-1", "version": 4}
        value = seed.definition("workspace", "environment", ref)
        self.assertEqual(value["authoringVersion"], 2)
        nodes = value["workGraph"]["workNodes"]
        self.assertEqual([node["id"] for node in nodes], ["collect", "summarize", "deliver"])
        for node in nodes:
            self.assertEqual(node["managedAgentRef"], ref)
            self.assertTrue(node["task"])
            self.assertFalse({"agentRef", "prompt", "model", "modelMode", "skills", "mcps"} & node.keys())
        self.assertEqual(nodes[1]["inputs"][0]["source"], "worknode:collect:result")


class WebhookAddressTest(unittest.TestCase):
    def test_configures_local_address_through_platform_api_with_revision(self):
        api = Mock()
        api.send.return_value = {"publicBaseUrl": "", "consolePublicBaseUrl": "https://console.example", "revision": 4}
        with patch.dict(seed.lib.os.environ, {"FUSION_LOCAL_VERIFY_WEBHOOK_PORT": "18081"}):
            seed.lib.ensure_local_webhook_address(api)
        self.assertEqual(api.send.call_count, 2)
        api.send.assert_called_with("POST", "/api/v1/connector-events/service", {
            "publicBaseUrl": "http://127.0.0.1:18081", "consolePublicBaseUrl": "https://console.example", "expectedRevision": 4})

    def test_preserves_existing_platform_address(self):
        api = Mock()
        api.send.return_value = {"publicBaseUrl": "https://hooks.example", "consolePublicBaseUrl": "https://console.example", "revision": 1}
        seed.lib.ensure_local_webhook_address(api)
        api.send.assert_called_once_with("GET", "/api/v1/connector-events/service")

    def test_configures_console_without_overwriting_webhook(self):
        api = Mock()
        api.send.return_value = {"publicBaseUrl": "https://hooks.example", "consolePublicBaseUrl": "", "revision": 2}
        seed.lib.ensure_local_webhook_address(api)
        api.send.assert_called_with("POST", "/api/v1/connector-events/service", {
            "publicBaseUrl": "https://hooks.example", "consolePublicBaseUrl": seed.lib.BASE_URL, "expectedRevision": 2})

    def test_does_not_hide_configuration_errors(self):
        api = Mock()
        api.send.side_effect = RuntimeError("storage unavailable")
        with self.assertRaisesRegex(RuntimeError, "storage unavailable"):
            seed.lib.ensure_local_webhook_address(api)


class PublishedRevisionTest(unittest.TestCase):
    def test_saved_draft_is_not_published(self):
        self.assertIsNone(seed.published_revision({"revision": 4, "publishedRevision": None}))

    def test_missing_record_is_not_published(self):
        self.assertIsNone(seed.published_revision(None))
        self.assertIsNone(seed.published_revision({"revision": 1}))

    def test_published_revision_is_returned(self):
        self.assertEqual(seed.published_revision({"revision": 4, "publishedRevision": 2}), 2)

    def test_bool_and_zero_are_rejected(self):
        self.assertIsNone(seed.published_revision({"publishedRevision": True}))
        self.assertIsNone(seed.published_revision({"publishedRevision": False}))
        self.assertIsNone(seed.published_revision({"publishedRevision": 0}))


if __name__ == "__main__":
    unittest.main()
