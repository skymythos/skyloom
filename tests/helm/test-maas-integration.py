#!/usr/bin/env python3
"""验证解耦后的外部 MaaS（Lyra）对接、禁用开关、Secret 隔离、NetworkPolicy 与旧 maas.builtin 拒绝。"""
import importlib.util
from pathlib import Path
import subprocess
import unittest

spec = importlib.util.spec_from_file_location("chart", Path(__file__).with_name("test-chart.py"))
chart = importlib.util.module_from_spec(spec)
spec.loader.exec_module(chart)


def external_maas_values():
    return {
        "enabled": True,
        "controlPlaneURL": "https://maas.example.test",
        "gatewayURL": "https://gateway.example.test/v1",
        "consoleURL": "https://maas.example.test",
        "issuer": "https://fusion.example.test/oidc",
        "existingSecret": "maas-management",
    }


def disabled_maas_values():
    return {"enabled": False}


class MaaSChartTests(unittest.TestCase):
    def test_disabled_by_default_renders_zero_maas_workloads_or_env(self):
        objects = chart.render()
        for _, name in objects:
            self.assertNotIn("fusion-maas-", name)
        pod = chart.cp(objects)
        container = pod["containers"][0]
        self.assertFalse(any(item["name"].startswith(("FUSION_MAAS_", "FUSION_OIDC_")) for item in container["env"]))
        self.assertFalse(any(item["name"] == "maas-integration" for item in pod["volumes"]))
        pg_policy = objects["NetworkPolicy", "fusion-postgresql"]["spec"]["ingress"][0]["from"]
        self.assertNotIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "ai-gateway"}}}, pg_policy)

    def test_builtin_mode_is_rejected_with_migration_guidance(self):
        error = chart.render({"maas": {"enabled": True, "builtin": {"enabled": True}}}, failure=True)
        self.assertIn("maas.builtin 已解耦移除", error)
        self.assertIn("deploy-lyra-bridge.sh", error)

    def test_external_mode_projects_only_integration_token_and_allows_ai_gateway_label(self):
        objects = chart.render({"maas": external_maas_values()})
        for _, name in objects:
            self.assertNotIn("fusion-maas-", name)
        pod = chart.cp(objects)
        env = {item["name"]: item for item in pod["containers"][0]["env"]}
        self.assertEqual(env["FUSION_MAAS_ENABLED"]["value"], "true")
        self.assertEqual(env["FUSION_MAAS_INTEGRATION_TOKEN_FILE"]["value"], "/var/run/secrets/fusion-maas/integration-token")
        volume = next(item for item in pod["volumes"] if item["name"] == "maas-integration")
        self.assertEqual(volume["secret"]["secretName"], "maas-management")
        self.assertEqual(volume["secret"]["items"], [{"key": "integration-token", "path": "integration-token"}])
        for container in pod["containers"][1:]:
            self.assertFalse(any(item["name"] == "maas-integration" for item in container.get("volumeMounts", [])))
        self.assertFalse(any(kind == "Secret" and name == "maas-management" for kind, name in objects))

        pg_policy = objects["NetworkPolicy", "fusion-postgresql"]["spec"]["ingress"][0]["from"]
        self.assertIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "ai-gateway"}}}, pg_policy)
        e2b_targets = [t for rule in objects["NetworkPolicy", "fusion-e2b-sandbox"]["spec"]["egress"] for t in rule.get("to", [])]
        self.assertIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "ai-gateway"}}}, e2b_targets)

    def test_custom_network_policy_disable_and_pod_labels(self):
        maas = external_maas_values()
        maas["networkPolicy"] = {"enabled": False}
        objects = chart.render({"maas": maas})
        pg_policy = objects["NetworkPolicy", "fusion-postgresql"]["spec"]["ingress"][0]["from"]
        self.assertNotIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "ai-gateway"}}}, pg_policy)

        maas["networkPolicy"] = {"enabled": True, "podLabels": {"app.kubernetes.io/name": "custom-lyra"}}
        objects = chart.render({"maas": maas})
        pg_policy = objects["NetworkPolicy", "fusion-postgresql"]["spec"]["ingress"][0]["from"]
        self.assertIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "custom-lyra"}}}, pg_policy)

    def test_missing_secret_http_and_env_override_are_rejected(self):
        values = external_maas_values()
        values["existingSecret"] = ""
        self.assertIn("existingSecret", chart.render({"maas": values}, failure=True))
        values = external_maas_values()
        values["controlPlaneURL"] = "http://maas.example.test"
        self.assertIn("HTTPS", chart.render({"maas": values}, failure=True))
        for url in ("https://token@maas.example.test", "https://maas.example.test?token=x"):
            values["controlPlaneURL"] = url
            self.assertIn("URL", chart.render({"maas": values}, failure=True))
        self.assertIn("extraEnv", chart.render(
            {"controlPlane": {"extraEnv": [{"name": "FUSION_MAAS_ENABLED", "value": "true"}]}},
            failure=True,
        ))
        self.assertIn("oidcProvider", chart.render(
            {"controlPlane": {"extraEnv": [{"name": "FUSION_OIDC_ENABLED", "value": "true"}]}},
            failure=True,
        ))

    def test_explicit_local_http_and_oidc_client_secret(self):
        values = external_maas_values()
        values.update({"controlPlaneURL": "http://maas.local", "allowHTTP": True})
        oidc = {"enabled": True, "issuer": "https://fusion.example.test/oidc", "existingSecret": "oidc-clients"}
        pod = chart.cp(chart.render({"maas": values, "oidcProvider": oidc}))
        env = {item["name"]: item for item in pod["containers"][0]["env"]}
        self.assertEqual(env["FUSION_OIDC_ENABLED"]["value"], "true")
        self.assertEqual(env["FUSION_OIDC_CLIENTS_JSON"]["valueFrom"], {"secretKeyRef": {"name": "oidc-clients", "key": "clients-json"}})
        self.assertNotIn("value", env["FUSION_OIDC_CLIENTS_JSON"])
        self.assertIn("existingSecret", chart.render({"maas": disabled_maas_values(), "oidcProvider": {"enabled": True}}, failure=True))
        oidc["issuer"] = "https://different.example.test/oidc"
        self.assertIn("必须一致", chart.render({"maas": values, "oidcProvider": oidc}, failure=True))
        self.assertIn("local", chart.render({"maas": values, **chart.cloud_values()}, "kubernetes", failure=True))

    def test_selection_changes_do_not_replace_persistence_or_secrets(self):
        before = chart.render({"maas": disabled_maas_values()})
        after = chart.render({"maas": external_maas_values()}, upgrade=True)
        for key, resource in before.items():
            if key[0] in ("PersistentVolumeClaim", "Secret"):
                self.assertEqual(resource, after[key])

    def test_chart_passes_helm_lint(self):
        chart_dir = Path(__file__).resolve().parent / "fusion-harness"
        if not chart_dir.is_dir():
            chart_dir = Path(__file__).resolve().parents[2] / "deploy" / "helm" / "fusion-harness"
        test_values = chart_dir / "ci" / "test-values.yaml"
        proc = subprocess.run(["helm", "lint", str(chart_dir), "-f", str(test_values)], capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, msg=f"{proc.stdout}\n{proc.stderr}")


if __name__ == "__main__":
    unittest.main()
