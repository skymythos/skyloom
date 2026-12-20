"""假飞书服务的部署、连接器配置和群绑定。每日简报场景用它让 Run 的结论投递到假飞书群。

控制面经 FUSION_LARK_OPEN_BASE_URL 把飞书开放平台请求发给集群内的 fake-lark（见 agents-e2e.yaml），不连接任何线上飞书。
"""

import json
import subprocess
import urllib.request

import capabilities
import client
import smoke

NAME = "fake-lark"
ADMIN_PORT = 18093
CHAT_ID = "oc_e2e_daily_brief"
ORGANIZATION = "00000000-0000-4000-8000-000000000001"


class FakeLark:
    """假飞书服务的部署和管理接口。管理请求经 port-forward 到达服务。"""

    def __init__(self, ctx):
        self.ctx = ctx
        self.token = capabilities.mcp_token(smoke.STATE)
        self.process = None

    def start(self):
        image = capabilities.control_plane_image(smoke.STATE)
        manifest = capabilities.service_manifest(smoke.NAMESPACE, image, NAME, "fake_lark.py", "E2E_LARK_ADMIN_TOKEN", self.token)
        capabilities.ensure_service(self.ctx.kubectl, manifest, NAME)
        self.process = subprocess.Popen(
            ["kubectl", "--context", smoke.KUBE_CONTEXT, "--namespace", smoke.NAMESPACE, "port-forward",
             f"service/{NAME}", f"{ADMIN_PORT}:{capabilities.MCP_PORT}"],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        client.poll_until(self.healthy, timeout=60, interval=1)

    def stop(self):
        if self.process:
            self.process.terminate()

    def healthy(self):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{ADMIN_PORT}/healthz", timeout=3):
                return True
        except OSError:
            return False

    def messages(self, chat_id=""):
        request = urllib.request.Request(f"http://127.0.0.1:{ADMIN_PORT}/admin/messages?chat_id={chat_id}",
                                         headers={"Authorization": f"Bearer {self.token}"})
        with urllib.request.urlopen(request, timeout=10) as response:
            return json.loads(response.read())["messages"]


def connector_revision(ctx):
    """已保存飞书连接器的 revision；还没有保存过时为 0。"""
    try:
        return ctx.admin.request("GET", "/api/v1/enterprise-connector/get",
                                 query={"organizationId": ORGANIZATION, "provider": "feishu"}).get("revision", 0)
    except client.APIError as error:
        if error.status == 404:
            return 0
        raise


def save_connector(ctx, public_base_url):
    """保存启用消息的飞书连接器。租户经 FUSION_LARK_OPEN_BASE_URL 指向的假飞书发现。
    假飞书刚部署时，集群内的 Service 规则可能还没生效，控制面返回 502；轮询到成功。"""
    def attempt():
        body = {"organizationId": ORGANIZATION, "provider": "feishu", "region": "feishu", "appId": "cli_e2e_fake",
                "externalTenantId": "", "appSecret": "fake-app-secret", "publicBaseUrl": public_base_url,
                "loginEnabled": False, "contentEnabled": False, "messageEnabled": True, "autoProvision": False,
                "expectedRevision": connector_revision(ctx)}
        try:
            return ctx.admin.request("POST", "/api/v1/enterprise-connector/save", body)
        except client.APIError as error:
            if error.status == 502:
                return None
            raise
    return client.poll_until(attempt, timeout=60, interval=3)


def bind_group(ctx):
    """经 chat-binding-save 绑定群。长连接会话还没起来时返回 503，轮询到成功。"""
    def attempt():
        try:
            return ctx.admin.request("POST", "/api/v1/lark/chat-binding-save",
                                     {"workspaceId": ctx.workspace, "externalChatId": CHAT_ID, "chatType": "group"})
        except client.APIError as error:
            if error.status == 503:
                return None
            raise
    return client.poll_until(attempt, timeout=90, interval=2)
