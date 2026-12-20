#!/usr/bin/env python3
"""Unit tests for deploy/tools/post-deploy-probe.py."""

from __future__ import annotations

import importlib.util
from pathlib import Path
import unittest


def _load_probe():
    path = Path(__file__).resolve().parents[2] / "deploy/tools/post-deploy-probe.py"
    spec = importlib.util.spec_from_file_location("post_deploy_probe", path)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


probe = _load_probe()


class PostDeployProbeTest(unittest.TestCase):
    def test_verify_deployments_checks_ready_and_expected_digest(self):
        payload = {
            "items": [
                {
                    "metadata": {"name": "fusion-control-plane"},
                    "spec": {
                        "replicas": 1,
                        "template": {
                            "spec": {
                                "containers": [
                                    {"image": "docker.io/library/fusion-control-plane@sha256:aaa"}
                                ]
                            }
                        },
                    },
                    "status": {"readyReplicas": 1},
                }
            ]
        }
        errs, summary = probe.verify_deployments(
            payload, {"fusion-control-plane": "docker.io/library/fusion-control-plane@sha256:aaa"}
        )
        self.assertEqual(errs, [])
        self.assertEqual(summary["fusion-control-plane"]["readyReplicas"], 1)

        bad_errs, _ = probe.verify_deployments(
            payload, {"fusion-control-plane": "docker.io/library/fusion-control-plane@sha256:bbb"}
        )
        self.assertTrue(any("missing expected" in e for e in bad_errs))

    def test_verify_gateway_routes_and_endpoints(self):
        gws = {
            "items": [
                {
                    "metadata": {"name": "fusion-gateway"},
                    "status": {"conditions": [{"type": "Programmed", "status": "True"}]},
                }
            ]
        }
        routes = {
            "items": [
                {
                    "metadata": {"name": "fusion-console"},
                    "status": {"parents": [{"conditions": [{"type": "Accepted", "status": "True"}]}]},
                }
            ]
        }
        self.assertEqual(probe.verify_gateway_routes(gws, routes), [])

        def fake_fetch(url: str, _ca: str):
            if url.endswith("/healthz"):
                return 200, '{"data":{"status":"ok"}}'
            if url.endswith("/readyz"):
                return 200, '{"status":"ready"}'
            return 200, "<!doctype html>"

        ep_errs, checks = probe.evaluate_endpoints("https://harness.dev.skymythos.ai", "/ca.crt", fake_fetch)
        self.assertEqual(ep_errs, [])
        self.assertEqual(checks["/readyz"]["status"], 200)


if __name__ == "__main__":
    unittest.main()
