#!/usr/bin/env python3
"""离线验证工作区来源的默认关闭、可信配置与最小只读授权。"""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("chart", Path(__file__).with_name("test-chart.py"))
chart = importlib.util.module_from_spec(spec)
spec.loader.exec_module(chart)


class WorkspaceSourceTests(unittest.TestCase):
    def env(self, values=None):
        pod = chart.cp(chart.render(values))
        return {item["name"]: item.get("value") for item in pod["containers"][0]["env"]}

    def test_defaults_do_not_attest_unreviewed_storage_or_images(self):
        env = self.env()
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_CSI_DRIVERS"], "")
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES"], "")
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_LOCAL_PROVISIONERS"], "")
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_LOCAL_STORAGE_ROOT"], "")

    def test_local_profile_binds_explicit_local_provisioner_and_node_read(self):
        objects = chart.render({}, 'local')
        container = chart.cp(objects)["containers"][0]
        env = {item["name"]: item.get("value") for item in container["env"]}
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_LOCAL_PROVISIONERS"], "rancher.io/local-path")
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_LOCAL_STORAGE_ROOT"], "/var/lib/rancher/k3s/storage")
        role = objects["ClusterRole", "chart-test-fusion-workspace-source"]
        self.assertIn({"apiGroups": [""], "resources": ["nodes"], "verbs": ["get"]}, role["rules"])

    def test_exact_platform_allowlists(self):
        image = "registry.example/runner@sha256:" + "a" * 64
        env = self.env({"controlPlane": {"workspaceSource": {
            "csiDrivers": ["disk.csi.example", "other.csi.example"], "runnerImages": [image]}}})
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_CSI_DRIVERS"], "disk.csi.example,other.csi.example")
        self.assertEqual(env["FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES"], image)

    def test_invalid_source_configuration_is_rejected(self):
        for config in ({"runnerImages": ["runner:latest"]}, {"csiDrivers": ["bad,driver"]},
                       {"csiDrivers": ["same.csi", "same.csi"]}, {"unknown": True}):
            self.assertIn("workspaceSource", chart.render({"controlPlane": {"workspaceSource": config}}, failure=True))

    def test_source_permissions_cannot_mutate_volume_or_existing_proof(self):
        objects = chart.render()
        source = objects["ClusterRole", "chart-test-fusion-workspace-source"]
        self.assertEqual(source["rules"], [
            {"apiGroups": [""], "resources": ["persistentvolumes"], "verbs": ["get"]},
            {"apiGroups": ["storage.k8s.io"], "resources": ["storageclasses"], "verbs": ["get"]}])
        role = objects["Role", "fusion-sandbox-manager"]
        rules = [rule for rule in role["rules"] if "configmaps" in rule["resources"]]
        self.assertEqual(rules, [{"apiGroups": [""], "resources": ["configmaps"], "verbs": ["create", "get"]}])
        binding = objects["ClusterRoleBinding", "chart-test-fusion-workspace-source"]
        self.assertEqual(binding["roleRef"]["name"], source["metadata"]["name"])
        self.assertEqual(binding["subjects"], [{"kind": "ServiceAccount", "name": "fusion-control-plane", "namespace": "chart-test"}])


if __name__ == "__main__":
    unittest.main()
