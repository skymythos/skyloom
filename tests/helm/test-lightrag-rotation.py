#!/usr/bin/env python3
"""离线验证 LightRAG API Key 轮换保护的 Helm lookup 分支。"""
import base64
import http.server
import json
from pathlib import Path
import subprocess
import tempfile
import threading
import unittest
from urllib.parse import urlsplit

import yaml


REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
CHART = ROOT / "fusion-harness"
FIXTURE = CHART / "ci" / "test-values.yaml"
COMPONENTS = CHART / "ci" / "components-values.yaml"
NAMESPACE = "chart-test"
SECRET_NAME = "lightrag-data-plane-secrets"
GROUP_RESOURCES = {
    "apps/v1": [("deployments", "Deployment", True), ("statefulsets", "StatefulSet", True)],
    "batch/v1": [("jobs", "Job", True), ("cronjobs", "CronJob", True)],
    "networking.k8s.io/v1": [("ingresses", "Ingress", True), ("networkpolicies", "NetworkPolicy", True)],
    "rbac.authorization.k8s.io/v1": [
        ("roles", "Role", True), ("rolebindings", "RoleBinding", True),
        ("clusterroles", "ClusterRole", False), ("clusterrolebindings", "ClusterRoleBinding", False),
    ],
}
CORE_RESOURCES = [
    ("secrets", "Secret", True), ("configmaps", "ConfigMap", True),
    ("persistentvolumeclaims", "PersistentVolumeClaim", True), ("services", "Service", True),
    ("serviceaccounts", "ServiceAccount", True),
]


class KubernetesAPI(http.server.BaseHTTPRequestHandler):
    """只实现 Helm lookup 所需的 discovery 和一个指定 Secret 的 GET。"""

    api_key = b""

    def log_message(self, _format, *_args):
        # BaseHTTPRequestHandler 默认会写访问日志；测试不得输出凭据或请求内容。
        return

    def respond(self, body, status=200):
        encoded = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == "/version":
            return self.respond({"major": "1", "minor": "36", "gitVersion": "v1.36.0"})
        if path == "/api":
            return self.respond({"kind": "APIVersions", "apiVersion": "v1", "versions": ["v1"]})
        if path == "/apis":
            groups = []
            for group_version in GROUP_RESOURCES:
                group, version = group_version.rsplit("/", 1)
                item = {"groupVersion": group_version, "version": version}
                groups.append({"name": group, "versions": [item], "preferredVersion": item})
            return self.respond({"kind": "APIGroupList", "apiVersion": "v1", "groups": groups})
        if path == "/api/v1":
            return self.respond({
                "kind": "APIResourceList", "apiVersion": "v1", "groupVersion": "v1",
                "resources": self.resources(CORE_RESOURCES),
            })
        for group_version, resources in GROUP_RESOURCES.items():
            if path == f"/apis/{group_version}":
                return self.respond({"kind": "APIResourceList", "apiVersion": "v1",
                                     "groupVersion": group_version, "resources": self.resources(resources)})
        if path == f"/api/v1/namespaces/{NAMESPACE}/secrets/{SECRET_NAME}":
            return self.respond({
                "apiVersion": "v1", "kind": "Secret",
                "metadata": {
                    "name": SECRET_NAME, "namespace": NAMESPACE,
                    "labels": {"app.kubernetes.io/managed-by": "Helm"},
                    "annotations": {"meta.helm.sh/release-name": "fusion",
                                    "meta.helm.sh/release-namespace": NAMESPACE},
                },
                "data": {"api-key": base64.b64encode(self.api_key).decode()},
            })
        return self.respond({"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound"}, 404)

    @staticmethod
    def resources(items):
        return [{"name": name, "singularName": "", "namespaced": namespaced,
                 "kind": kind, "verbs": ["get", "list"]} for name, kind, namespaced in items]


class FakeCluster:
    def __init__(self, api_key):
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), KubernetesAPI)
        self.server.RequestHandlerClass.api_key = api_key.encode()
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)

    def __enter__(self):
        self.thread.start()
        return self

    def __exit__(self, *_exc):
        self.server.shutdown()
        self.thread.join()
        self.server.server_close()

    @property
    def url(self):
        return f"http://127.0.0.1:{self.server.server_port}"


def kubeconfig(server):
    return {
        "apiVersion": "v1", "kind": "Config",
        "clusters": [{"name": "fake", "cluster": {"server": server}}],
        "users": [{"name": "fake", "user": {}}],
        "contexts": [{"name": "fake", "context": {"cluster": "fake", "user": "fake", "namespace": NAMESPACE}}],
        "current-context": "fake",
    }


def render_against_fake_cluster(old_key, replacement_key, allow_change=False):
    with FakeCluster(old_key) as cluster, tempfile.TemporaryDirectory() as directory:
        temporary = Path(directory)
        config = temporary / "kubeconfig.yaml"
        overrides = temporary / "values.yaml"
        config.write_text(yaml.safe_dump(kubeconfig(cluster.url)))
        overrides.write_text(yaml.safe_dump({"lightrag": {
            "apiKey": replacement_key,
            "allowRuntimeCredentialChange": allow_change,
        }}))
        return subprocess.run([
            "helm", "template", "fusion", str(CHART), "--namespace", NAMESPACE,
            "--dry-run=server", "--disable-openapi-validation", "--kubeconfig", str(config),
            "-f", str(FIXTURE), "-f", str(COMPONENTS), "-f", str(overrides),
        ], capture_output=True, text=True)


class LightRAGRotationTests(unittest.TestCase):
    def assert_no_credential_diagnostic(self, result):
        # 成功渲染的 Secret 本身会出现在 Helm stdout；诊断不得回显 API Key。
        self.assertNotIn("old-test-key", result.stderr)
        self.assertNotIn("new-test-key", result.stderr)

    def test_unchanged_key_is_allowed(self):
        result = render_against_fake_cluster("old-test-key", "old-test-key")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_no_credential_diagnostic(result)

    def test_changed_key_is_rejected_without_maintenance_override(self):
        result = render_against_fake_cluster("old-test-key", "new-test-key")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("LightRAG API Key", result.stderr)
        self.assert_no_credential_diagnostic(result)

    def test_changed_key_is_allowed_with_maintenance_override(self):
        result = render_against_fake_cluster("old-test-key", "new-test-key", allow_change=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_no_credential_diagnostic(result)


if __name__ == "__main__":
    unittest.main()
