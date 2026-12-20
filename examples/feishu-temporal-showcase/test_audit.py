import argparse
import http.cookiejar
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from audit import Audit, audit_request, local_endpoint


class AuditTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        root = Path(self.directory.name)
        cookies = str(root / 'cookies')
        http.cookiejar.MozillaCookieJar(cookies).save()
        self.args = argparse.Namespace(base='http://localhost:18080', cookies=cookies,
            workspace='ws', flow='audit', revision=1, state=root/'events.json', profile='test')
        self.worker = Audit(self.args)
        self.request = {'messageId': 'om_1', 'request': '检查 RUM 依赖'}
        self.snapshot = ({'commit': 'a'*40}, [{'name': 'repository.tar.gz'}])

    def test_prefix_group_sender_and_mentions(self):
        event = {'chat_id': 'oc_test', 'sender_type': 'user', 'message_id': 'om_1',
                 'content': '@Bot /automation 检查 RUM 依赖  ', 'mentions': [{'name': 'Bot'}]}
        self.assertEqual(audit_request(event, 'oc_test'), self.request)
        for change in [{'chat_id': 'oc_other'}, {'sender_type': 'bot'}, {'message_id': 'evil/path'},
                       {'content': '/automation'}, {'content': '检查 RUM /automation'}, {'content': '/automationx 检查'},
                       {'content': ['not-text']}, {'content': '/automation '+'x'*6001}]:
            with self.subTest(change=change):
                self.assertIsNone(audit_request({**event, **change}, 'oc_test'))

    def test_lost_response_reuses_frozen_input_and_idempotency_key(self):
        with patch('audit.snapshot', return_value=self.snapshot) as source, \
             patch.object(self.worker, 'api', side_effect=[TimeoutError(), {'id': 'run-1'}]) as api:
            with self.assertRaises(TimeoutError):
                self.worker.submit(self.request)
            self.worker.submit(self.request)
            self.worker.submit(self.request)
            self.assertEqual(source.call_count, 1)
            self.assertEqual(api.call_count, 2)
            self.assertEqual(api.call_args_list[0], api.call_args_list[1])
            self.assertEqual(api.call_args[0][1]['inputs']['request'], self.request['request'])
        with patch.object(self.worker, 'api') as api:
            self.worker.submit(self.request)
            api.assert_not_called()

    def test_pending_creation_recovers_after_revision_change(self):
        with patch('audit.snapshot', return_value=self.snapshot), \
             patch.object(self.worker, 'api', side_effect=TimeoutError()):
            with self.assertRaises(TimeoutError):
                self.worker.submit(self.request)
        self.args.revision = 2
        with patch.object(self.worker, 'api', return_value={'id': 'run-1'}) as api:
            self.worker.reconcile()
            self.assertEqual(api.call_args[0][1]['revision'], 1)

    def test_reply_failure_retries_delivery_without_rerunning_model(self):
        with patch('audit.snapshot', return_value=self.snapshot), \
             patch.object(self.worker, 'api', return_value={'id': 'run-1'}):
            self.worker.submit(self.request)
        run = {'id': 'run-1', 'status': 'succeeded', 'nodes': [{'output': {'result': {'summary': '没有发现 RUM', 'commit': 'a'*40}}}]}
        with patch.object(self.worker, 'api', return_value=run) as api, \
             patch.object(self.worker, 'reply', side_effect=[RuntimeError(), {'message_id': 'reply-1'}]) as reply:
            with self.assertRaises(RuntimeError):
                self.worker.reconcile()
            self.worker.reconcile()
            self.worker.reconcile()
            self.assertEqual(reply.call_count, 2)
            self.assertEqual(api.call_count, 2)
            self.assertTrue(all(c[0][0].startswith('/api/v1/cowork/run-get?') for c in api.call_args_list))
        self.assertTrue(next(iter(json.loads(self.args.state.read_text()).values()))['delivered'])

    def test_reply_uses_original_message_stable_uuid_and_no_mentions(self):
        job = {**self.request, 'repository': {'commit': 'a'*40}, 'runId': 'run-1'}
        run = {'status': 'succeeded', 'nodes': [{'output': {'result': {'summary': '<at user_id="all">警告</at>', 'commit': 'a'*40}}}]}
        with patch('audit.subprocess.check_output', return_value=b'{"ok":true,"data":{"message_id":"reply"}}') as command:
            self.worker.reply(job, run)
            self.worker.reply(job, run)
            self.assertEqual(command.call_args_list[0], command.call_args_list[1])
            args = command.call_args[0][0]
            self.assertEqual(args[args.index('--message-id')+1], 'om_1')
            self.assertIn('--reply-in-thread', args)
            self.assertLessEqual(len(args[args.index('--idempotency-key')+1]), 50)
            self.assertNotIn(b'<at ', command.call_args[1]['input'])
        with patch('audit.subprocess.check_output', return_value=b'{"ok":false,"error":{"code":403}}'):
            with self.assertRaises(RuntimeError):
                self.worker.reply(job, run)

    def test_unverified_commit_never_becomes_a_conclusion(self):
        job = {**self.request, 'repository': {'commit': 'a'*40}, 'runId': 'run-1'}
        run = {'status': 'succeeded', 'nodes': [{'output': {'result': {
            'summary': '错误快照的结论', 'commit': 'b'*40}}}]}
        with patch('audit.subprocess.check_output', return_value=b'{"ok":true,"data":{}}') as command:
            self.worker.reply(job, run)
            text = command.call_args[1]['input'].decode()
            self.assertNotIn('错误快照的结论', text)
            self.assertIn('未生成可验证结论', text)

    def test_plain_text_result_and_repair_run_have_distinct_replies(self):
        job = {**self.request, 'repository': {'commit': 'a'*40}, 'runId': 'run-1'}
        run = {'status': 'succeeded', 'nodes': [{'output': {'result': 'commit '+ 'a'*40 + ' 未发现 RUM'}}]}
        with patch('audit.subprocess.check_output', return_value=b'{"ok":true,"data":{}}') as command:
            self.worker.reply(job, run)
            first = command.call_args
            self.assertIn('未发现 RUM', first[1]['input'].decode())
            self.worker.reply({**job, 'runId': 'run-2'}, run)
            second = command.call_args
            index = first[0][0].index('--idempotency-key')+1
            self.assertNotEqual(first[0][0][index], second[0][0][index])

    def test_natural_json_conclusion_preserves_evidence_and_scope(self):
        job = {**self.request, 'repository': {'commit': 'a'*40}, 'runId': 'run-1'}
        result = json.dumps({'commit': 'a'*40, 'conclusion': '未发现 RUM',
            'evidence': ['index.html:27 本地脚本'], 'scope': '源码与锁文件', 'uncovered': ['线上注入']})
        run = {'status': 'succeeded', 'nodes': [{'output': {'result': result}}]}
        text = self.worker.reply_text(job, run)
        for value in ['未发现 RUM', 'index.html:27', '源码与锁文件', '线上注入']:
            self.assertIn(value, text)
        self.assertNotIn('未生成可验证结论', text)

    def test_remote_endpoints_rejected_before_cookie_read(self):
        with self.assertRaises(ValueError):
            local_endpoint('https://example.com')
        self.assertEqual(local_endpoint('http://localhost:14568/'), 'http://localhost:14568')
        self.args.base = 'https://example.com'
        with self.assertRaises(ValueError):
            Audit(self.args)

    def test_snapshot_uses_pinned_commit_and_content_digest(self):
        import hashlib
        from audit import snapshot
        self.args.s3_endpoint = 'http://localhost:14568'
        self.args.bucket = 'fusion-artifacts'
        calls = []
        def run(command, **options):
            calls.append(command)
            if command[0] == 'gh':
                options['stdout'].write(b'repository archive bytes')
        with patch('audit.subprocess.check_output', return_value=json.dumps({'sha': 'a'*40}).encode()), \
             patch('audit.subprocess.run', side_effect=run):
            metadata, files = snapshot(self.args)
        self.assertIn('a'*40, calls[0][-1])
        self.assertEqual(metadata['commit'], 'a'*40)
        self.assertEqual(files[0]['sha256'], hashlib.sha256(b'repository archive bytes').hexdigest())
        self.assertEqual(files[0]['sizeBytes'], len(b'repository archive bytes'))
        self.assertEqual(calls[1][0], 'aws')
        with patch('audit.subprocess.check_output', return_value=b'{"sha":"--help"}'), \
             patch('audit.subprocess.run') as command:
            with self.assertRaises(ValueError):
                snapshot(self.args)
            command.assert_not_called()

    def test_api_uses_real_http_envelope_origin_and_idempotency(self):
        from http.server import BaseHTTPRequestHandler, HTTPServer
        import threading
        received = []
        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                received.append((self.headers['Origin'], self.headers['Idempotency-Key'],
                    json.loads(self.rfile.read(int(self.headers['Content-Length'])))))
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b'{"code":"ok","data":{"id":"run-http"}}')
            def log_message(self, *args):
                pass
        with HTTPServer(('127.0.0.1', 0), Handler) as server:
            self.args.base = f'http://127.0.0.1:{server.server_port}'
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                self.assertEqual(self.worker.api('/create', {'request': '检查 RUM'}, 'key'), {'id': 'run-http'})
                self.assertEqual(received, [(self.args.base, 'key', {'request': '检查 RUM'})])
            finally:
                server.shutdown()
                thread.join()

    def test_listener_filters_before_submit_and_survives_invalid_event(self):
        from audit import main
        from unittest.mock import MagicMock
        argv = ['audit.py', '--cookies', self.args.cookies, '--workspace', 'ws', '--revision', '1',
                '--chat-id', 'oc_test', '--profile', 'test', '--state', str(self.args.state), '--duration', '1']
        process = MagicMock()
        process.stdout = ['invalid-json\n', json.dumps({'chat_id': 'oc_test', 'sender_type': 'user',
            'message_id': 'om_1', 'content': '/automation 检查 RUM 依赖'})+'\n']
        process.wait.return_value = 0
        process.poll.return_value = 0
        worker = MagicMock()
        with patch('sys.argv', argv), patch('audit.Audit', return_value=worker), \
             patch('audit.subprocess.Popen') as command:
            command.return_value.__enter__.return_value = process
            main()
            worker.submit.assert_called_once_with(self.request)
            self.assertIn('select(.chat_id == "oc_test")', command.call_args[0][0])
        process.wait.return_value = 1
        with patch('sys.argv', argv), patch('audit.Audit', return_value=worker), \
             patch('audit.subprocess.Popen') as command:
            command.return_value.__enter__.return_value = process
            with self.assertRaises(RuntimeError):
                main()


if __name__ == '__main__':
    unittest.main()
