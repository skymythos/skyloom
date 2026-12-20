import unittest
from showcase import message_request


class MessageRequestTest(unittest.TestCase):
    def test_only_target_chat_user_command_and_exact_repository(self):
        event = {"chat_id": "oc_test", "sender_type": "user", "message_id": "om_1",
                 "content": "@Bot /showcase temporal https://github.com/SkyMythos-ai/fusion-harness/pull/135"}
        self.assertEqual(message_request(event, "oc_test"), (135, "feishu:om_1"))
        markdown = {**event, "content": "@Bot /showcase temporal [https://github.com/SkyMythos-ai/fusion-harness/pull/135](https://github.com/SkyMythos-ai/fusion-harness/pull/135)"}
        self.assertEqual(message_request(markdown, "oc_test"), (135, "feishu:om_1"))
        for patch in [{"chat_id": "oc_other"}, {"sender_type": "bot"}, {"message_id": ""},
                      {"content": "normal message"},
                      {"content": "/showcase temporal https://github.com/other/repo/pull/1"},
                      {"content": "/showcase temporal https://github.com/SkyMythos-ai/fusion-harness/pull/135evil"}]:
            with self.subTest(patch=patch):
                self.assertIsNone(message_request({**event, **patch}, "oc_test"))

class FusionTriggerTest(unittest.TestCase):
    def test_feishu_and_pr_reuse_one_persisted_run(self):
        import argparse
        import http.cookiejar
        import json
        from http.server import BaseHTTPRequestHandler, HTTPServer
        from pathlib import Path
        import tempfile
        import threading
        from unittest.mock import patch
        from showcase import Fusion
        received = []

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                received.append((self.path, self.headers['Idempotency-Key'],
                    json.loads(self.rfile.read(int(self.headers['Content-Length'])))))
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b'{"code":"ok","data":{"id":"run-test"}}')

            def log_message(self, *args):
                pass

        with tempfile.TemporaryDirectory() as directory, HTTPServer(('127.0.0.1', 0), Handler) as server:
            cookies = str(Path(directory) / 'cookies')
            http.cookiejar.MozillaCookieJar(cookies).save()
            args = argparse.Namespace(base=f'http://127.0.0.1:{server.server_port}',
                cookies=cookies, state=Path(directory) / "state.json", workspace='ws', flow='flow', revision=1)
            fixture = Path(directory) / "module-ref.json"
            fixture.write_text(json.dumps({"name": "202-status-fault.tar.gz", "uri": "s3://local/source"}))
            args.module_ref = fixture
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                with patch('showcase.github_pr', return_value={'number': 135, 'head': 'sha'}):
                    first = Fusion(args).start(135, 'feishu:message-1')
                    second = Fusion(args).start(135, 'github:135:sha')
                self.assertEqual(first['runId'], second['runId'])
                self.assertEqual(len(received), 1)
                self.assertTrue(second['reused'])
                self.assertEqual(first['pr'], second['pr'])
                self.assertEqual(received[0][0], '/api/v1/cowork/run-create')
                self.assertEqual(received[0][2]['definitionId'], 'flow')
                self.assertEqual(received[0][2]['revision'], 1)
                self.assertEqual(received[0][2]['inputs']['source_files'][0]['name'], '202-status-fault.tar.gz')
            finally:
                server.shutdown()
                thread.join()

    def test_never_sends_local_cookie_to_remote_fusion(self):
        import argparse
        from showcase import Fusion
        with self.assertRaises(ValueError):
            Fusion(argparse.Namespace(base='https://example.com', cookies='not-read'))


if __name__ == "__main__":
    unittest.main()
