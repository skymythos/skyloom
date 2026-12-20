#!/usr/bin/env python3
"""验证旧 ApiGo 账户接入退役后不会继续注入登录凭据。"""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("chart", Path(__file__).with_name("test-chart.py"))
chart = importlib.util.module_from_spec(spec)
spec.loader.exec_module(chart)


class RetiredAccountLoginTests(unittest.TestCase):
    def test_profiles_do_not_project_retired_login_credentials(self):
        for profile in ("local", "minikube", "aliyun", "aws"):
            with self.subTest(profile=profile):
                values = chart.cloud_values() if profile == "minikube" else chart.profile_values(profile)
                pod = chart.cp(chart.render(values, profile))
                container = pod["containers"][0]
                self.assertFalse(any(e["name"].startswith("FUSION_APIGO_") for e in container["env"]))
                self.assertFalse(any(v["name"] == "apigo-oidc" for v in pod["volumes"]))
                self.assertFalse(any(v["name"] == "apigo-oidc" for v in container["volumeMounts"]))

    def test_obsolete_values_fail_instead_of_silently_removing_login(self):
        for enabled in (False, True):
            with self.subTest(enabled=enabled):
                error = chart.render({"controlPlane": {"apigoOIDC": {"enabled": enabled}}}, failure=True)
                self.assertIn("apigoOIDC", error)


if __name__ == "__main__":
    unittest.main()
