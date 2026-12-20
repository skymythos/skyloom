"""Fusion Agents e2e 的能力素材：把 fixtures 打成 ZIP 包，并在集群内部署测试 MCP 服务。

Skill 和 CLI 包来自 fixtures/ 目录。MCP 服务运行 mcp_server.py，镜像沿用控制面镜像（其中有 python3）。
MCP 凭据只写入状态目录和 Kubernetes Secret，不进入 argv、日志或仓库。
"""

import hashlib
import io
import json
import pathlib
import secrets
import zipfile

HERE = pathlib.Path(__file__).resolve().parent
FIXTURES = HERE / "fixtures"
SKILL_FIXTURE, CLI_FIXTURE = FIXTURES / "e2e-mark-skill", FIXTURES / "e2e-count-cli"
SKILL_MARK, CLI_MARK, MCP_MARK = "SKILL_MARK=skill-5d1", "CLI_MARK=cli-8e4", "MCP_MARK=mcp-3b7"
MCP_NAME, MCP_PORT = "e2e-mcp", 8080
# 所有文件使用同一个时间，同样的内容得到同样的 ZIP。
ZIP_TIME = (2026, 1, 1, 0, 0, 0)


def pack(directory, replacements=None):
    """把目录打成 ZIP。replacements 替换文本文件中的占位符，例如 CLI.md 的平台。保留可执行位。"""
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as archive:
        for path in sorted(p for p in pathlib.Path(directory).rglob("*") if p.is_file()):
            data = path.read_bytes()
            for old, new in (replacements or {}).items():
                data = data.replace(old.encode(), new.encode())
            info = zipfile.ZipInfo(path.relative_to(directory).as_posix(), ZIP_TIME)
            info.external_attr = (path.stat().st_mode & 0o777) << 16
            info.compress_type = zipfile.ZIP_DEFLATED
            archive.writestr(info, data)
    return buffer.getvalue()


def cli_package(platform):
    """测试 CLI 包，平台写入 CLI.md。"""
    return pack(CLI_FIXTURE, {"PLATFORM": platform})


def mcp_url(namespace):
    return f"http://{MCP_NAME}.{namespace}.svc.cluster.local:{MCP_PORT}/mcp"


def mcp_token(state):
    """返回测试 MCP 的凭据。第一次调用时生成，以 0600 保存在状态目录。"""
    path = pathlib.Path(state) / "mcp-token"
    if not path.exists():
        path.write_text(secrets.token_hex(24), encoding="utf-8")
        path.chmod(0o600)
    return path.read_text(encoding="utf-8").strip()


def mcp_manifest(namespace, image, token):
    """测试 MCP 服务的 Kubernetes 对象：Secret、ConfigMap、Deployment 和 Service。"""
    return service_manifest(namespace, image, MCP_NAME, "mcp_server.py", "E2E_MCP_TOKEN", token)


def service_manifest(namespace, image, name, script, token_env, token):
    """运行 agents_e2e 目录中一个 Python 脚本的测试服务。令牌放在 Secret 中，以 token_env 交给脚本。"""
    labels = {"app.kubernetes.io/name": name, "app.kubernetes.io/part-of": "fusion-e2e"}
    meta = {"name": name, "namespace": namespace, "labels": labels}
    source = (HERE / script).read_text(encoding="utf-8")
    # 脚本变化时 Pod 模板随之变化，Deployment 重建 Pod，运行新脚本。
    digest = hashlib.sha256(source.encode()).hexdigest()[:16]
    container = {
        "name": "mcp", "image": image, "command": ["python3", f"/app/{script}"],
        "env": [{"name": "PORT", "value": str(MCP_PORT)},
                {"name": token_env, "valueFrom": {"secretKeyRef": {"name": name, "key": "token"}}}],
        "ports": [{"name": "http", "containerPort": MCP_PORT}],
        "readinessProbe": {"httpGet": {"path": "/healthz", "port": "http"}, "periodSeconds": 2},
        "volumeMounts": [{"name": "app", "mountPath": "/app"}],
        "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True, "capabilities": {"drop": ["ALL"]}},
    }
    pod = {"securityContext": {"runAsNonRoot": True, "runAsUser": 10001, "seccompProfile": {"type": "RuntimeDefault"}},
           "containers": [container], "volumes": [{"name": "app", "configMap": {"name": name}}]}
    return {"apiVersion": "v1", "kind": "List", "items": [
        {"apiVersion": "v1", "kind": "Secret", "metadata": meta, "type": "Opaque", "stringData": {"token": token}},
        {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta,
         "data": {script: source}},
        {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta,
         "spec": {"replicas": 1, "selector": {"matchLabels": labels},
                  "template": {"metadata": {"labels": labels, "annotations": {"fusion.io/script-sha256": digest}},
                               "spec": pod}}},
        {"apiVersion": "v1", "kind": "Service", "metadata": meta,
         "spec": {"selector": labels, "ports": [{"name": "http", "port": MCP_PORT, "targetPort": "http"}]}},
    ]}


def control_plane_image(state):
    """读取 deploy-agents-e2e.sh 推送的控制面镜像。"""
    for line in (pathlib.Path(state) / "images.yaml").read_text(encoding="utf-8").splitlines():
        if line.strip().startswith("controlPlane:"):
            return line.split(":", 1)[1].strip()
    raise RuntimeError("images.yaml 中没有 controlPlane 镜像")


def ensure_service(kubectl, manifest, name):
    """应用测试服务的对象，等待 Deployment 就绪。凭据经 stdin 进入 kubectl。"""
    kubectl("apply", "-f", "-", input=json.dumps(manifest))
    kubectl("rollout", "status", f"deployment/{name}", "--timeout", "120s")


def ensure_mcp_server(kubectl, namespace, state):
    """部署或更新测试 MCP 服务，等待就绪，返回服务地址。凭据经 stdin 进入 kubectl。"""
    ensure_service(kubectl, mcp_manifest(namespace, control_plane_image(state), mcp_token(state)), MCP_NAME)
    return mcp_url(namespace)
