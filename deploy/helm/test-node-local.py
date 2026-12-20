#!/usr/bin/env python3
"""验证 fusion-node-local 的真实 Helm 渲染与无效配置拒绝。"""

import copy
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).parent / "fusion-node-local"
BASE_VALUES = {
    "storageClassName": "fusion-node-local",
    "rootPath": "/var/lib/fusion/server-data",
    "volumes": [
        {
            "name": "fusion-server-node-a",
            "claimName": "fusion-server-data",
            "nodeHostname": "ap-northeast-1.10.123.67.55",
            "directory": "server-a",
            "size": "20Gi",
        },
        {
            "name": "fusion-server-node-b",
            "claimName": "fusion-server-data-b",
            "nodeHostname": "ap-northeast-1.10.123.67.56",
            "directory": "server-b",
            "size": "40Gi",
        },
    ],
}


class NodeLocalChartTest(unittest.TestCase):
    def render(self, values):
        with tempfile.TemporaryDirectory(prefix="fusion-node-local-") as temp_dir:
            values_path = Path(temp_dir) / "values.json"
            values_path.write_text(json.dumps(values), encoding="utf-8")
            return subprocess.run(
                [
                    "helm",
                    "template",
                    "node-local",
                    str(CHART),
                    "--namespace",
                    "fusion-system",
                    "-f",
                    str(values_path),
                ],
                check=False,
                capture_output=True,
                text=True,
                env=dict(os.environ),
            )

    def test_static_resources_are_prebound_and_retained(self):
        result = self.render(BASE_VALUES)
        self.assertEqual(result.returncode, 0, result.stderr)
        objects = [item for item in yaml.safe_load_all(result.stdout) if item]
        by_kind = {}
        for item in objects:
            by_kind.setdefault(item["kind"], []).append(item)

        self.assertEqual(set(by_kind), {"StorageClass", "PersistentVolume", "PersistentVolumeClaim"})
        self.assertEqual(len(by_kind["StorageClass"]), 1)
        storage_class = by_kind["StorageClass"][0]
        self.assertEqual(storage_class["provisioner"], "kubernetes.io/no-provisioner")
        self.assertEqual(storage_class["volumeBindingMode"], "WaitForFirstConsumer")
        self.assertEqual(storage_class["reclaimPolicy"], "Retain")
        self.assertNotIn("storageclass.kubernetes.io/is-default-class", storage_class["metadata"].get("annotations", {}))

        pvs = {item["metadata"]["name"]: item for item in by_kind["PersistentVolume"]}
        pvcs = {item["metadata"]["name"]: item for item in by_kind["PersistentVolumeClaim"]}
        self.assertEqual(len(pvs), len(BASE_VALUES["volumes"]))
        self.assertEqual(len(pvcs), len(BASE_VALUES["volumes"]))
        for volume in BASE_VALUES["volumes"]:
            pv = pvs[volume["name"]]
            pvc = pvcs[volume["claimName"]]
            self.assertEqual(pv["spec"]["local"]["path"], BASE_VALUES["rootPath"] + "/" + volume["directory"])
            expressions = pv["spec"]["nodeAffinity"]["required"]["nodeSelectorTerms"][0]["matchExpressions"]
            self.assertEqual(expressions, [{"key": "kubernetes.io/hostname", "operator": "In", "values": [volume["nodeHostname"]]}])
            self.assertEqual(pv["spec"]["persistentVolumeReclaimPolicy"], "Retain")
            self.assertEqual(pv["spec"]["claimRef"], {"namespace": "fusion-system", "name": volume["claimName"]})
            self.assertEqual(pvc["spec"]["volumeName"], volume["name"])
            self.assertEqual(pvc["spec"]["storageClassName"], BASE_VALUES["storageClassName"])
            self.assertEqual(pv["spec"]["storageClassName"], BASE_VALUES["storageClassName"])
            self.assertEqual(pvc["spec"]["resources"]["requests"]["storage"], volume["size"])
            for item in (pv, pvc):
                self.assertEqual(item["metadata"]["annotations"]["helm.sh/resource-policy"], "keep")
        self.assertEqual(storage_class["metadata"]["annotations"]["helm.sh/resource-policy"], "keep")

    def test_default_values_require_volume_entries(self):
        result = subprocess.run(
            ["helm", "template", "node-local", str(CHART)],
            check=False,
            capture_output=True,
            text=True,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("volumes", result.stderr)

    def test_invalid_node_and_directory_are_rejected(self):
        for key, value in (("nodeHostname", ""), ("nodeHostname", "a" * 64), ("directory", "../escape"), ("directory", "a/b")):
            with self.subTest(key=key, value=value):
                values = copy.deepcopy(BASE_VALUES)
                values["volumes"][0][key] = value
                result = self.render(values)
                self.assertNotEqual(result.returncode, 0)

    def test_same_directory_on_same_node_is_rejected(self):
        values = copy.deepcopy(BASE_VALUES)
        values["volumes"][1]["nodeHostname"] = values["volumes"][0]["nodeHostname"]
        values["volumes"][1]["directory"] = values["volumes"][0]["directory"]
        result = self.render(values)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("duplicate volume directory", result.stderr)

    def test_same_directory_on_different_nodes_is_allowed(self):
        values = copy.deepcopy(BASE_VALUES)
        values["volumes"][1]["directory"] = values["volumes"][0]["directory"]
        result = self.render(values)
        self.assertEqual(result.returncode, 0, result.stderr)
        pvs = [item for item in yaml.safe_load_all(result.stdout) if item and item["kind"] == "PersistentVolume"]
        self.assertEqual(len(pvs), 2)
        self.assertTrue(all(item["spec"]["local"]["path"].endswith("/server-a") for item in pvs))
        self.assertEqual(
            {item["spec"]["nodeAffinity"]["required"]["nodeSelectorTerms"][0]["matchExpressions"][0]["values"][0] for item in pvs},
            {volume["nodeHostname"] for volume in values["volumes"]},
        )

    def test_unsafe_root_path_is_rejected(self):
        values = copy.deepcopy(BASE_VALUES)
        values["rootPath"] = "/var/lib/../etc"
        result = self.render(values)
        self.assertNotEqual(result.returncode, 0)

    def test_duplicate_pv_or_claim_names_are_rejected(self):
        for key in ("name", "claimName"):
            with self.subTest(key=key):
                values = copy.deepcopy(BASE_VALUES)
                values["volumes"][1][key] = values["volumes"][0][key]
                result = self.render(values)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("duplicate", result.stderr)


if __name__ == "__main__":
    unittest.main()
