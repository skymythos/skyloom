#!/usr/bin/env python3
"""用一次性本地 PostgreSQL 验证发布目录同步，不连接任何安装点。"""
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import time
import unittest
import uuid
from urllib.parse import urlsplit, urlunsplit

REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
SQL = (ROOT / 'fusion-harness/files/runtime-catalog/sync.sql').read_text()
OLD = 'registry.example/runtime@sha256:' + 'a' * 64
NEW = 'registry.example/runtime@sha256:' + 'b' * 64
CUSTOM = 'registry.example/custom@sha256:' + 'c' * 64
NEXT = 'registry.example/runtime@sha256:' + 'd' * 64


def chart_module():
    spec = importlib.util.spec_from_file_location('runtime_catalog_chart', Path(__file__).with_name('test-chart.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class RuntimeCatalogHookTests(unittest.TestCase):
    def test_direct_helm_install_upgrade_and_rollback_run_sync_with_same_images(self):
        chart = chart_module()
        for profile in ('local', 'kubernetes'):
            for upgrade in (False, True):
                objects = chart.render(chart.profile_values(profile), profile, upgrade=upgrade)
                job = objects['Job', 'fusion-runtime-catalog-sync']
                annotations = job['metadata']['annotations']
                self.assertEqual(annotations['helm.sh/hook'], 'post-install,post-upgrade,post-rollback')
                self.assertEqual(annotations['helm.sh/hook-delete-policy'], 'before-hook-creation')
                pod = job['spec']['template']['spec']
                self.assertFalse(pod['automountServiceAccountToken'])
                env = {e['name']: e for e in pod['containers'][0]['env']}
                args = chart.cp(objects)['containers'][0]['args']
                self.assertIn('-runner-image=' + env['FUSION_TARGET_RUNTIME_IMAGE']['value'], args)
                self.assertIn('-development-environment-image=' + env['FUSION_TARGET_DEVELOPMENT_IMAGE']['value'], args)
                self.assertEqual(env['FUSION_DATABASE_URL']['valueFrom']['secretKeyRef']['key'], 'database-url')
                self.assertEqual(objects['ConfigMap', 'fusion-runtime-catalog-sync']['data']['sync.sql'].strip(), SQL.strip())
                policy = objects['NetworkPolicy', 'fusion-postgresql']['spec']['ingress']
                selectors = [entry['podSelector']['matchLabels'] for rule in policy for entry in rule['from']]
                self.assertIn({'app.kubernetes.io/name': 'fusion-runtime-catalog-sync'}, selectors)

    def test_external_database_and_legacy_adoption_use_explicit_inputs(self):
        chart = chart_module()
        objects = chart.render({'postgresql': {'external': {'existingSecret': 'external-db'}},
                                'images': {'developmentEnvironment': NEXT},
                                'runtimeCatalogSync': {'previousImages': {'runtime': OLD, 'developmentEnvironment': OLD}}})
        env = {e['name']: e for e in objects['Job', 'fusion-runtime-catalog-sync']['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(env['FUSION_DATABASE_URL']['valueFrom']['secretKeyRef']['name'], 'external-db')
        self.assertEqual(env['FUSION_PREVIOUS_RUNTIME_IMAGE']['value'], OLD)
        self.assertEqual(env['FUSION_TARGET_DEVELOPMENT_IMAGE']['value'], NEXT)
        error = chart.render({'controlPlane': {'extraArgs': ['--development-environment-image=' + CUSTOM]}}, failure=True)
        self.assertIn('不得覆盖 development-environment-image', error)


class RuntimeCatalogSyncTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.container = None
        cls.database = 'fusion_catalog_sync_' + uuid.uuid4().hex[:12]
        cls.external = next((os.environ[k] for k in ('FUSION_TEST_DATABASE_URL', 'TEST_COWORK_DATABASE_URL',
                                                   'FUSION_TEST_POSTGRES_DSN') if os.environ.get(k)), '')
        if cls.external:
            parsed = urlsplit(cls.external)
            if parsed.scheme not in ('postgres', 'postgresql') or parsed.hostname not in ('localhost', '127.0.0.1', '::1'):
                raise AssertionError('catalog tests only accept a local PostgreSQL test URL')
            created = subprocess.run(['psql', cls.external, '-Xq', '-v', 'ON_ERROR_STOP=1',
                                      '-c', 'CREATE DATABASE ' + cls.database], capture_output=True)
            if created.returncode:
                raise AssertionError('could not create isolated catalog test database')
            cls.test_url = urlunsplit(parsed._replace(path='/' + cls.database))
            return
        cls.container = 'fusion-catalog-sync-' + uuid.uuid4().hex[:12]
        subprocess.run(['docker', 'run', '--detach', '--name', cls.container,
                        '--tmpfs', '/var/lib/postgresql/data', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
                        'postgres:16'], check=True, capture_output=True)
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            ready = subprocess.run(['docker', 'exec', cls.container, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres'], capture_output=True)
            if ready.returncode == 0:
                return
            time.sleep(0.2)
        subprocess.run(['docker', 'rm', '-f', cls.container], check=True, capture_output=True)
        raise AssertionError('throwaway PostgreSQL did not start')

    @classmethod
    def tearDownClass(cls):
        if cls.container:
            subprocess.run(['docker', 'rm', '-f', cls.container], check=True, capture_output=True)
        else:
            dropped = subprocess.run(['psql', cls.external, '-Xq', '-v', 'ON_ERROR_STOP=1',
                                      '-c', 'DROP DATABASE ' + cls.database + ' WITH (FORCE)'], capture_output=True)
            if dropped.returncode:
                raise AssertionError('could not remove isolated catalog test database')

    def psql(self, sql, env=None, success=True):
        args = ['psql', self.test_url] if self.external else ['docker', 'exec', '-i']
        if not self.external:
            for key, value in (env or {}).items():
                args += ['-e', key + '=' + value]
            args += [self.container, 'psql', '-U', 'postgres']
        args += ['-X', '-qAt', '-v', 'ON_ERROR_STOP=1']
        result = subprocess.run(args, input=sql, env=dict(os.environ, **(env or {})), text=True, capture_output=True)
        if success:
            self.assertEqual(result.returncode, 0, result.stderr)
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout)
        return result

    def setUp(self):
        self.psql('DROP SCHEMA public CASCADE; CREATE SCHEMA public; ' +
                  'CREATE TABLE sandbox_runtime_catalog (id smallint PRIMARY KEY, configuration jsonb NOT NULL, '
                  'revision bigint NOT NULL, updated_by text NOT NULL, updated_at timestamptz NOT NULL);')
        self.catalog = {
            'development': {'defaultImageId': 'ubuntu-24-04', 'images': [
                {'id': 'ubuntu-24-04', 'name': 'Ubuntu', 'image': OLD, 'operatingSystem': 'ubuntu'}],
                'sizes': [{'id': 'standard', 'cpuRequestMillis': 2000}], 'clusterIds': ['cluster-a']},
            'workflow': {'image': OLD, 'clusterIds': ['cluster-a']},
            'agents': {'image': OLD, 'maxRetentionSeconds': 86400},
            'serverless': {'image': OLD},
        }

    def seed(self, catalog=None):
        raw = json.dumps(catalog or self.catalog).replace("'", "''")
        self.psql("INSERT INTO sandbox_runtime_catalog VALUES (1, '" + raw + "', 3, 'admin', now());")

    def sync(self, target=NEW, previous=OLD, development=None, success=True):
        return self.psql(SQL, {
            'FUSION_TARGET_RUNTIME_IMAGE': target,
            'FUSION_TARGET_DEVELOPMENT_IMAGE': development or target,
            'FUSION_PREVIOUS_RUNTIME_IMAGE': previous,
            'FUSION_PREVIOUS_DEVELOPMENT_IMAGE': previous,
            'FUSION_INSTALLATION_ID': 'catalog-test',
        }, success)

    def state(self):
        output = self.psql("SELECT json_build_object('catalog',configuration,'revision',revision,'actor',updated_by) "
                           'FROM sandbox_runtime_catalog WHERE id=1;').stdout
        return json.loads(output)

    def test_legacy_upgrade_updates_all_projections_without_changing_other_configuration(self):
        self.seed()
        self.sync()
        state = self.state()
        expected = copy.deepcopy(self.catalog)
        expected['development']['images'][0]['image'] = NEW
        for purpose in ('workflow', 'agents', 'serverless'):
            expected[purpose]['image'] = NEW
        self.assertEqual(state, {'catalog': expected, 'revision': 4, 'actor': 'deployment/runtime-catalog-sync'})

    def test_unified_directory_custom_images_and_resources_are_preserved(self):
        self.catalog['images'] = [
            {'id': 'ubuntu-24-04', 'name': 'Runtime', 'image': OLD, 'enabled': True, 'uses': ['development', 'workflow']},
            {'id': 'custom', 'name': 'Custom', 'image': CUSTOM, 'enabled': False, 'uses': ['development']},
        ]
        self.catalog['development']['images'].append({'id': 'custom', 'image': CUSTOM})
        self.seed()
        self.sync()
        current = self.state()['catalog']
        self.assertEqual(current['images'][0]['image'], NEW)
        self.assertEqual(current['images'][1], self.catalog['images'][1])
        self.assertEqual(current['development']['sizes'], self.catalog['development']['sizes'])
        self.assertEqual(current['development']['clusterIds'], ['cluster-a'])

    def test_repeated_upgrade_and_rollback_use_durable_baseline(self):
        self.seed()
        self.sync()
        self.sync(previous='')
        self.assertEqual(self.state()['revision'], 4)
        self.sync(target=NEXT, previous='')
        self.assertEqual(self.state()['catalog']['workflow']['image'], NEXT)
        self.sync(target=OLD, previous=NEW)
        self.assertEqual(self.state()['catalog']['workflow']['image'], OLD)
        self.assertEqual(self.state()['revision'], 6)

    def test_administrator_change_is_not_replaced_on_next_release(self):
        self.seed()
        self.sync()
        self.psql("UPDATE sandbox_runtime_catalog SET configuration = jsonb_set(configuration, '{workflow,image}', "
                  "to_jsonb('" + CUSTOM + "'::text)), revision=revision+1;")
        self.sync(target=NEXT, previous='')
        self.assertEqual(self.state()['catalog']['workflow']['image'], CUSTOM)
        self.assertEqual(self.state()['catalog']['development']['images'][0]['image'], NEXT)

    def test_legacy_omission_without_previous_baseline_blocks_release(self):
        self.seed()
        result = self.sync(previous='', success=False)
        self.assertIn('no trusted previous image', result.stderr)
        self.assertEqual(self.state()['revision'], 3)
        self.assertEqual(self.state()['catalog'], self.catalog)
        # 失败事务不写入错误基线，提供可信旧镜像后可接续。
        self.sync()
        self.assertEqual(self.state()['revision'], 4)

    def test_fresh_install_records_baseline_without_revision_churn(self):
        self.seed()
        self.sync(target=OLD, previous='')
        self.assertEqual(self.state()['revision'], 3)
        self.sync(previous='')
        self.assertEqual(self.state()['catalog']['workflow']['image'], NEW)

    def test_shared_image_split_and_duplicate_targets_roll_back(self):
        self.seed()
        result = self.sync(development=NEXT, success=False)
        self.assertIn('different targets', result.stderr)
        self.assertEqual(self.state()['catalog'], self.catalog)
        self.catalog['images'] = [
            {'id': 'old', 'image': OLD}, {'id': 'existing-new', 'image': NEW}]
        self.psql('DELETE FROM sandbox_runtime_catalog;')
        self.seed()
        result = self.sync(success=False)
        self.assertIn('duplicate directory image', result.stderr)
        self.assertEqual(self.state()['revision'], 3)

    def test_transaction_failure_does_not_commit_catalog_or_baseline(self):
        self.seed()
        self.psql("CREATE FUNCTION reject_catalog_update() RETURNS trigger LANGUAGE plpgsql AS $$ "
                  "BEGIN RAISE EXCEPTION 'injected storage failure'; END $$; "
                  "CREATE TRIGGER reject_catalog BEFORE UPDATE ON sandbox_runtime_catalog "
                  "FOR EACH ROW EXECUTE FUNCTION reject_catalog_update();")
        result = self.sync(success=False)
        self.assertIn('injected storage failure', result.stderr)
        self.assertEqual(self.state()['revision'], 3)
        self.assertEqual(self.psql("SELECT to_regclass('sandbox_runtime_deployment_images') IS NULL;").stdout.strip(), 't')
        self.psql('DROP TRIGGER reject_catalog ON sandbox_runtime_catalog;')
        self.sync()
        self.assertEqual(self.state()['revision'], 4)

    def test_distinct_historical_runtime_and_development_images_converge(self):
        self.catalog['workflow']['image'] = CUSTOM
        self.catalog['agents']['image'] = CUSTOM
        self.catalog['serverless']['image'] = CUSTOM
        self.seed()
        self.psql(SQL, {
            'FUSION_TARGET_RUNTIME_IMAGE': NEW, 'FUSION_TARGET_DEVELOPMENT_IMAGE': NEW,
            'FUSION_PREVIOUS_RUNTIME_IMAGE': CUSTOM, 'FUSION_PREVIOUS_DEVELOPMENT_IMAGE': OLD,
            'FUSION_INSTALLATION_ID': 'catalog-test',
        })
        expected = copy.deepcopy(self.catalog)
        expected['development']['images'][0]['image'] = NEW
        for purpose in ('workflow', 'agents', 'serverless'):
            expected[purpose]['image'] = NEW
        self.assertEqual(self.state()['catalog'], expected)

    def test_invalid_target_does_not_change_catalog(self):
        self.seed()
        self.sync(target='runtime:latest', success=False)
        self.assertEqual(self.state()['catalog'], self.catalog)


if __name__ == '__main__':
    unittest.main()
