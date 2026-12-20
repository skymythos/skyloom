"""把 e2e 环境的平台 LLM 网关指向集群内的假 Anthropic 服务（fake_llm.py）。幂等。

前置：deploy-agents-e2e.sh 已完成。不使用任何真实模型或凭据。
用法：python3 use_fake_llm.py
"""

import pathlib
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import capabilities  # noqa: E402
import client  # noqa: E402
import smoke  # noqa: E402

NAME = "fake-llm"
URL = f"http://{NAME}.{smoke.NAMESPACE}.svc.cluster.local:8080"


def kubectl(*args, **kwargs):
    return smoke.kubectl(*args, **kwargs)


def deploy():
    manifest = capabilities.service_manifest(smoke.NAMESPACE, capabilities.control_plane_image(smoke.STATE),
                                             NAME, "fake_llm.py", "UNUSED_TOKEN", "unused")
    capabilities.ensure_service(kubectl, manifest, NAME)


def repoint():
    credentials = client.load_credentials(smoke.STATE / "credentials.env")
    admin = client.Client(credentials["FUSION_E2E_BASE_URL"])
    admin.login(credentials["FUSION_E2E_ADMIN_EMAIL"], credentials["FUSION_E2E_ADMIN_PASSWORD"])
    gateway = admin.request("GET", "/api/v1/llm-gateway/get", query={"id": smoke.GATEWAY_ID})
    if gateway["baseUrl"] == URL:
        return
    body = {"gateway": {k: gateway[k] for k in ("id", "name", "protocols", "models")} | {"baseUrl": URL, "revision": gateway["revision"]},
            "expectedRevision": gateway["revision"]}
    admin.request("POST", "/api/v1/llm-gateway/save", body)


if __name__ == "__main__":
    deploy()
    repoint()
    print("gateway ->", URL)
