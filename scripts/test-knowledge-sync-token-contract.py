#!/usr/bin/env python3
"""验证平台统一 OpenAPI Key 的认证边界、管理契约与开放端点安全声明。"""
from pathlib import Path
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[1]


class OpenApiKeyContractTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.api = yaml.safe_load((ROOT / 'api/openapi/bundle/openapi.yaml').read_text())
        cls.paths = cls.api['paths']
        cls.schemas = cls.api['components']['schemas']
        cls.schemes = cls.api['components']['securitySchemes']

    def test_security_schemes_and_retired_routes(self):
        self.assertEqual(self.schemes['openApiKey']['type'], 'http')
        self.assertEqual(self.schemes['openApiKey']['scheme'], 'bearer')
        self.assertEqual(self.schemes['openApiKey']['bearerFormat'], 'fok_<id>_<secret>')
        self.assertNotIn('agentFlowToken', self.schemes)
        self.assertNotIn('knowledgeSyncImportToken', self.schemes)
        for retired in [
            '/api/v1/agent-flows/token-create',
            '/api/v1/agent-flows/token-list',
            '/api/v1/agent-flows/token-revoke',
            '/api/v1/knowledge-sync/token-get',
            '/api/v1/knowledge-sync/token-create',
            '/api/v1/knowledge-sync/token-revoke',
        ]:
            self.assertNotIn(retired, self.paths)

    def test_management_and_exposed_endpoints_security(self):
        prefix = '/api/v1/openapi-keys/'
        for action, method in [
            ('scope-catalog', 'get'),
            ('list', 'get'),
            ('get', 'get'),
            ('events', 'get'),
            ('create', 'post'),
            ('update', 'post'),
            ('renew', 'post'),
            ('rotate', 'post'),
            ('revoke', 'post'),
            ('rebind-owner', 'post'),
        ]:
            with self.subTest(action=action):
                self.assertEqual(self.paths[prefix + action][method]['security'], [{'sessionCookie': []}])
        for secret_action in ('create', 'rotate'):
            op = self.paths[prefix + secret_action]['post']
            self.assertFalse(any(p.get('name') == 'Idempotency-Key' for p in op.get('parameters', [])))

        exposed = [
            ('/api/v1/agent-flows/run-create', 'post'),
            ('/api/v1/agent-flows/run-receipt', 'get'),
            ('/api/v1/cowork/run-get', 'get'),
            ('/api/v1/cowork/run-list', 'get'),
            ('/api/v1/knowledge-sync/import', 'post'),
            ('/api/v1/knowledge-base/list-workspace', 'get'),
            ('/api/v1/knowledge-base/search', 'post'),
            ('/api/v1/knowledge-document/list', 'get'),
            ('/api/v1/knowledge-document/get', 'get'),
            ('/api/v1/knowledge-document/content', 'get'),
        ]
        for path, method in exposed:
            with self.subTest(exposed=path):
                schemes = {name for item in self.paths[path][method]['security'] for name in item}
                self.assertEqual(schemes, {'openApiKey', 'sessionCookie'})

    def test_aliases_resolve_to_the_contract_operations(self):
        rows = [line.split('\t') for line in (ROOT / 'api/openapi/http-api-migration-matrix.tsv').read_text().splitlines()]
        aliases = {row[0]: row for row in rows if row[0].startswith('openApiKey.')}
        self.assertEqual(len(aliases), 10)
        for alias, row in aliases.items():
            method, path = row[3], row[4]
            self.assertIn(path, self.paths, f"{alias} path missing: {path}")
            self.assertIn(method.lower(), self.paths[path])

    def test_schema_shapes_do_not_leak_secret_or_hash(self):
        metadata = self.schemas['OpenApiKey']
        self.assertNotIn('token', metadata['properties'])
        self.assertNotIn('secretHash', metadata['properties'])
        created = self.schemas['OpenApiKeyCreated']
        self.assertEqual(set(created['required']), {'key', 'token'})


if __name__ == '__main__':
    unittest.main()
