#!/usr/bin/env python3
"""验证默认内嵌 MaaS（ai-gateway）、关闭开关、外部独立模式、Secret 隔离与升级资源保留。"""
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
        "builtin": {"enabled": False},
    }


def disabled_maas_values():
    return {"enabled": False}


class MaaSChartTests(unittest.TestCase):
    def test_builtin_enabled_by_default_renders_shared_pg_workloads_and_isolated_secrets(self):
        objects = chart.render()
        for kind, name in (
            ("Deployment", "fusion-maas-control-plane"),
            ("Deployment", "fusion-maas-gateway"),
            ("StatefulSet", "fusion-maas-redis"),
            ("PersistentVolumeClaim", "fusion-maas-reports"),
            ("Service", "fusion-maas-control-plane"),
            ("Service", "fusion-maas-internal"),
            ("Service", "fusion-maas-gateway"),
            ("Service", "fusion-maas-redis"),
            ("Secret", "fusion-maas-runtime"),
            ("Secret", "fusion-maas-integration"),
            ("Secret", "fusion-maas-oidc-clients"),
            ("ConfigMap", "fusion-maas-postgres-bootstrap"),
            ("NetworkPolicy", "fusion-maas-control-plane"),
            ("NetworkPolicy", "fusion-maas-gateway"),
            ("NetworkPolicy", "fusion-maas-redis"),
        ):
            self.assertIn((kind, name), objects)

        maas_cp = objects["Deployment", "fusion-maas-control-plane"]["spec"]["template"]["spec"]
        init_names = [c["name"] for c in maas_cp["initContainers"]]
        self.assertEqual(init_names, ["bootstrap-maas-postgres", "initialize-maas-schema"])
        bootstrap = maas_cp["initContainers"][0]
        bootstrap_env = {e["name"]: e for e in bootstrap["env"]}
        self.assertEqual(bootstrap_env["PGHOST"]["value"], "fusion-postgresql")
        self.assertEqual(bootstrap_env["MAAS_POSTGRES_DATABASE"]["value"], "ai_gateway")
        self.assertEqual(bootstrap_env["MAAS_POSTGRES_USER"]["value"], "ai_gateway")
        maas_cp_env = {e["name"]: e["value"] for e in maas_cp["containers"][0]["env"] if "value" in e}
        self.assertEqual(
            maas_cp_env["PLATFORM_DATA_PROMETHEUS_BASE_URL"],
            "http://fusion-greptimedb.chart-test.svc:4000/v1/prometheus",
        )
        explicit_prom = chart.render({"observability": {"greptimeDB": {"enabled": False, "queryEndpoint": "http://prom.example:4000/"}}})
        explicit_env = {
            e["name"]: e["value"]
            for e in explicit_prom["Deployment", "fusion-maas-control-plane"]["spec"]["template"]["spec"]["containers"][0]["env"]
            if "value" in e
        }
        self.assertEqual(
            explicit_env["PLATFORM_DATA_PROMETHEUS_BASE_URL"],
            "http://prom.example:4000/v1/prometheus",
        )

        cp_pod = chart.cp(objects)
        cp_env = {item["name"]: item for item in cp_pod["containers"][0]["env"]}
        self.assertEqual(cp_env["FUSION_MAAS_ENABLED"]["value"], "true")
        self.assertEqual(cp_env["FUSION_OIDC_ENABLED"]["value"], "true")
        self.assertEqual(cp_env["FUSION_OIDC_CLIENTS_JSON"]["valueFrom"], {
            "secretKeyRef": {"name": "fusion-maas-oidc-clients", "key": "clients-json"},
        })
        volume = next(item for item in cp_pod["volumes"] if item["name"] == "maas-integration")
        self.assertEqual(volume["secret"]["secretName"], "fusion-maas-integration")
        # 最小凭据隔离：integration Secret 不包含 runtime/encryption 密钥
        integration_secret = objects["Secret", "fusion-maas-integration"]["stringData"]
        self.assertEqual(set(integration_secret), {"integration-token"})

        pg_policy = objects["NetworkPolicy", "fusion-postgresql"]["spec"]["ingress"][0]["from"]
        self.assertIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "fusion-maas-control-plane"}}}, pg_policy)

    def test_disabled_switch_renders_zero_maas_workloads_or_env(self):
        objects = chart.render({"maas": disabled_maas_values()})
        for _, name in objects:
            self.assertNotIn("fusion-maas-", name)
        pod = chart.cp(objects)
        container = pod["containers"][0]
        self.assertFalse(any(item["name"].startswith(("FUSION_MAAS_", "FUSION_OIDC_")) for item in container["env"]))
        self.assertFalse(any(item["name"] == "maas-integration" for item in pod["volumes"]))
        pg_policy = objects["NetworkPolicy", "fusion-postgresql"]["spec"]["ingress"][0]["from"]
        self.assertNotIn({"podSelector": {"matchLabels": {"app.kubernetes.io/name": "fusion-maas-control-plane"}}}, pg_policy)

    def test_external_mode_projects_only_integration_token_into_control_plane(self):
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
        builtin_install = chart.render()
        builtin_upgrade = chart.render({}, upgrade=True)
        for key, resource in builtin_install.items():
            if key[0] in ("PersistentVolumeClaim", "Secret"):
                self.assertEqual(resource, builtin_upgrade[key])

    def test_builtin_maas_passes_helm_lint(self):
        chart_dir = Path(__file__).resolve().parents[2] / "deploy" / "helm" / "fusion-harness"
        test_values = chart_dir / "ci" / "test-values.yaml"
        cases = (
            ["helm", "lint", str(chart_dir), "-f", str(test_values)],
            [
                "helm",
                "lint",
                str(chart_dir),
                "-f",
                str(test_values),
                "--set",
                "maas.builtin.persistence.existingClaim=existing-reports",
            ],
        )
        for cmd in cases:
            proc = subprocess.run(cmd, capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, msg=f"{' '.join(cmd)}\n{proc.stdout}\n{proc.stderr}")


if __name__ == "__main__":
    unittest.main()
