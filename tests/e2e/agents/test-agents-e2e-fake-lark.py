#!/usr/bin/env python3
"""假飞书开放平台服务的单元测试：路由、消息记录和 /admin 鉴权。不需要集群。"""

import json
import pathlib
import sys
import threading
import unittest
import urllib.error
import urllib.request

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import client  # noqa: E402
import fake_lark  # noqa: E402
import lark  # noqa: E402

AUTH = {"Authorization": f"Bearer {fake_lark.TOKEN}"}


class RouteTest(unittest.TestCase):
    def setUp(self):
        self.outbox = fake_lark.Outbox()

    def call(self, method, path, body=None, query=None, headers=None):
        return fake_lark.route(self.outbox, method, path, query or {}, body or {}, headers or {})

    def test_token_requires_credentials(self):
        status, value = self.call("POST", "/open-apis/auth/v3/tenant_access_token/internal", {"app_id": "a", "app_secret": "s"})
        self.assertEqual((status, value["code"], value["tenant_access_token"]), (200, 0, fake_lark.TOKEN))
        _, rejected = self.call("POST", "/open-apis/auth/v3/tenant_access_token/internal", {"app_id": "a"})
        self.assertEqual(rejected["code"], 10003)

    def test_open_apis_need_the_issued_token(self):
        status, _ = self.call("GET", "/open-apis/tenant/v2/tenant/query")
        self.assertEqual(status, 401)
        status, _ = self.call("POST", fake_lark.MESSAGES, {"receive_id": "oc_1"})
        self.assertEqual(status, 401)
        self.assertEqual(self.outbox.list(), [])

    def test_tenant_and_bot_are_fixed(self):
        _, tenant = self.call("GET", "/open-apis/tenant/v2/tenant/query", headers=AUTH)
        self.assertEqual(tenant["data"]["tenant"], fake_lark.TENANT)
        _, bot = self.call("GET", "/open-apis/bot/v3/info", headers=AUTH)
        self.assertEqual(bot["bot"]["open_id"], "ou_fake_bot")

    def test_unknown_path_is_not_implemented(self):
        status, value = self.call("GET", "/open-apis/contact/v3/users", headers=AUTH)
        self.assertEqual(status, 404)
        self.assertIn("GET /open-apis/contact/v3/users", value["msg"])

    def test_send_records_chat_type_and_text(self):
        content = json.dumps({"text": "流程已成功"}, ensure_ascii=False)
        status, value = self.call("POST", fake_lark.MESSAGES, {"receive_id": "oc_1", "msg_type": "text", "content": content},
                                  {"receive_id_type": "chat_id"}, AUTH)
        self.assertEqual((status, value["code"], value["data"]["message_id"]), (200, 0, "om_fake_1"))
        [record] = self.outbox.list()
        self.assertEqual((record["chat_id"], record["receive_id_type"], record["msg_type"], record["text"], record["reply_to"]),
                         ("oc_1", "chat_id", "text", "流程已成功", ""))

    def test_reply_records_the_root_message(self):
        self.call("POST", f"{fake_lark.MESSAGES}/om_root/reply", {"msg_type": "text", "content": "{}"}, headers=AUTH)
        [record] = self.outbox.list()
        self.assertEqual((record["reply_to"], record["chat_id"]), ("om_root", "om_root"))

    def test_post_message_text_joins_rows(self):
        content = json.dumps({"zh_cn": {"content": [[{"tag": "text", "text": "a"}, {"tag": "md", "text": "b"}], [{"tag": "text", "text": "c"}]]}})
        self.assertEqual(fake_lark.message_text("post", content), "a\nb\nc")

    def test_message_text_keeps_raw_content_for_cards_and_bad_json(self):
        self.assertEqual(fake_lark.message_text("interactive", '{"elements":[]}'), '{"elements":[]}')
        self.assertEqual(fake_lark.message_text("text", "not json"), "not json")
        self.assertEqual(fake_lark.message_text("text", None), "")

    def test_outbox_filters_by_chat_and_clears(self):
        self.outbox.add(chat_id="oc_1")
        self.outbox.add(chat_id="oc_2")
        self.assertEqual([m["chat_id"] for m in self.outbox.list("oc_2")], ["oc_2"])
        self.assertEqual(len(self.outbox.list()), 2)
        self.outbox.clear()
        self.assertEqual(self.outbox.list(), [])


class ServerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = fake_lark.serve(0, "admin-secret")
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()
        cls.base = f"http://127.0.0.1:{cls.server.server_address[1]}"

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def fetch(self, method, path, body=None, headers=None):
        data = body if isinstance(body, bytes) else None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(self.base + path, data=data, method=method, headers=headers or {})
        try:
            with urllib.request.urlopen(request, timeout=5) as response:
                return response.status, json.loads(response.read())
        except urllib.error.HTTPError as error:
            return error.code, json.loads(error.read())

    def test_message_flow_over_http(self):
        admin = {"Authorization": "Bearer admin-secret"}
        self.fetch("DELETE", "/admin/messages", headers=admin)
        self.assertEqual(self.fetch("GET", "/healthz")[0], 200)
        status, _ = self.fetch("POST", "/open-apis/im/v1/messages?receive_id_type=chat_id",
                               {"receive_id": "oc_http", "msg_type": "text", "content": json.dumps({"text": "hi"})}, AUTH)
        self.assertEqual(status, 200)
        _, listed = self.fetch("GET", "/admin/messages?chat_id=oc_http", headers=admin)
        self.assertEqual([(m["chat_id"], m["text"], m["receive_id_type"]) for m in listed["messages"]], [("oc_http", "hi", "chat_id")])
        self.assertEqual(self.fetch("GET", "/admin/messages?chat_id=other", headers=admin)[1], {"messages": []})
        self.fetch("DELETE", "/admin/messages", headers=admin)
        self.assertEqual(self.fetch("GET", "/admin/messages", headers=admin)[1], {"messages": []})

    def test_admin_requires_token(self):
        self.assertEqual(self.fetch("GET", "/admin/messages")[0], 401)
        self.assertEqual(self.fetch("GET", "/admin/messages", headers={"Authorization": "Bearer wrong"})[0], 401)

    def test_invalid_json_body_is_rejected(self):
        status, _ = self.fetch("POST", "/open-apis/im/v1/messages", b"{not json", AUTH)
        self.assertEqual(status, 400)


class StubAdmin:
    """按顺序回放响应或异常的管理员客户端，记录每次请求。"""

    def __init__(self, *outcomes):
        self.outcomes, self.calls = list(outcomes), []

    def request(self, method, path, body=None, query=None):
        self.calls.append((method, path, body, query))
        outcome = self.outcomes.pop(0)
        if isinstance(outcome, Exception):
            raise outcome
        return outcome


class Ctx:
    workspace = "ws-1"

    def __init__(self, admin):
        self.admin = admin


class DeliveryDriverTest(unittest.TestCase):
    def test_connector_revision_is_zero_when_not_saved(self):
        self.assertEqual(lark.connector_revision(Ctx(StubAdmin(client.APIError(404, {})))), 0)
        self.assertEqual(lark.connector_revision(Ctx(StubAdmin({"revision": 4}))), 4)

    def test_connector_revision_raises_other_errors(self):
        with self.assertRaises(client.APIError):
            lark.connector_revision(Ctx(StubAdmin(client.APIError(500, {}))))

    def test_save_connector_enables_messages_with_current_revision(self):
        admin = StubAdmin({"revision": 2}, {"id": "feishu", "revision": 3})
        saved = lark.save_connector(Ctx(admin), "http://localhost:18080")
        self.assertEqual(saved["revision"], 3)
        method, path, body, _ = admin.calls[1]
        self.assertEqual((method, path, body["expectedRevision"]), ("POST", "/api/v1/enterprise-connector/save", 2))
        self.assertEqual((body["messageEnabled"], body["loginEnabled"], body["region"], body["provider"]), (True, False, "feishu", "feishu"))
        self.assertEqual(body["publicBaseUrl"], "http://localhost:18080")

    def test_bind_group_retries_while_the_channel_is_not_ready(self):
        admin = StubAdmin(client.APIError(503, {}), {"externalChatId": lark.CHAT_ID})
        original = client.poll_until
        client.poll_until = lambda probe, timeout, interval=2.0: next(v for v in (probe() for _ in range(3)) if v)
        try:
            binding = lark.bind_group(Ctx(admin))
        finally:
            client.poll_until = original
        self.assertEqual(binding["externalChatId"], lark.CHAT_ID)
        self.assertEqual(admin.calls[1][2], {"workspaceId": "ws-1", "externalChatId": lark.CHAT_ID, "chatType": "group"})

    def test_bind_group_raises_other_errors(self):
        original = client.poll_until
        client.poll_until = lambda probe, timeout, interval=2.0: probe()
        try:
            with self.assertRaises(client.APIError):
                lark.bind_group(Ctx(StubAdmin(client.APIError(403, {}))))
        finally:
            client.poll_until = original


if __name__ == "__main__":
    unittest.main()
