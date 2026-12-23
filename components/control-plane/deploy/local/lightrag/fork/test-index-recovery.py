#!/usr/bin/env python3
"""Exercise actual retry/worker SQL against an isolated PostgreSQL database."""
import asyncio
import os
import runpy
import types
import uuid
from pathlib import Path

import asyncpg


async def main():
    module = runpy.run_path(str(Path(__file__).with_name("test-overlay-contract.py")))["_load_overlay"]()
    namespace = "kb_" + uuid.uuid4().hex

    opened_connections = []

    async def connect():
        connected = await asyncpg.connect(os.environ["FUSION_TEST_POSTGRES_DSN"])
        opened_connections.append(connected)
        return connected

    connection = await connect()
    await connection.execute("CREATE SCHEMA IF NOT EXISTS lightrag")
    await connection.execute("""CREATE TABLE IF NOT EXISTS lightrag.fusion_document_versions (
      namespace text, document_id text, version_id text, build_id text, serving_build_id text,
      title text, source_object_key text, source_sha256 text, source_content_type text,
      extracted_content text, previous_version_id text, state text, error_code text,
      created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
      PRIMARY KEY(namespace,document_id,version_id))""")
    records = {}
    chunks = {}
    inserts = []
    deleted = []
    close_worker_on_insert = set()

    async def get_status(key):
        return records.get(key)

    async def get_chunks(keys):
        return [chunks.get(key) for key in keys]

    async def insert(text, ids, file_paths):
        inserts.append((text, ids, file_paths))
        records[ids] = {"status": "processed", "chunks_list": [ids + "-chunk-0"]}
        chunks[ids + "-chunk-0"] = {"full_doc_id": ids, "file_path": file_paths, "content": text}
        if ids in close_worker_on_insert:
            close_worker_on_insert.remove(ids)
            await opened_connections[-1].close()

    async def delete(key):
        deleted.append(key)

    rag = types.SimpleNamespace(doc_status=types.SimpleNamespace(get_by_id_strict=get_status), text_chunks=types.SimpleNamespace(get_by_ids=get_chunks), ainsert=insert, adelete_by_doc_id=delete)
    module._metadata_connection = connect

    async def rag_for(_base, _namespace):
        return rag

    module._rag_for = rag_for

    async def read(*_):
        return b"unaltered source"

    async def extract(*_):
        return "unaltered source"

    module._read_object, module._extract_text = read, extract
    try:
        os.environ['FUSION_INDEX_LOCK_KEEPALIVE_SECONDS'] = '1'

        async def assert_writer_stops(trigger):
            started = asyncio.Event()
            stopped = asyncio.Event()

            async def writer():
                started.set()
                try:
                    await asyncio.Event().wait()
                finally:
                    stopped.set()

            parent = asyncio.create_task(
                module._run_with_advisory_keepalive(trigger, writer())
            )
            await started.wait()
            return parent, stopped

        alive_connection = types.SimpleNamespace(execute=lambda *_: asyncio.sleep(0))
        cancelled_parent, cancelled_writer = await assert_writer_stops(alive_connection)
        cancelled_parent.cancel()
        try:
            await cancelled_parent
        except asyncio.CancelledError:
            pass
        else:
            raise AssertionError('cancelled keepalive parent unexpectedly completed')
        assert cancelled_writer.is_set(), 'parent cancellation left native writer running'

        async def lost_lock(*_):
            raise ConnectionError('advisory lock connection lost')

        dead_connection = types.SimpleNamespace(execute=lost_lock)
        failed_parent, failed_writer = await assert_writer_stops(dead_connection)
        try:
            await failed_parent
        except ConnectionError:
            pass
        else:
            raise AssertionError('lost advisory lock did not fail the writer')
        assert failed_writer.is_set(), 'lost advisory lock left native writer running'

        await connection.execute("""INSERT INTO lightrag.fusion_document_versions
          (namespace,document_id,version_id,build_id,title,source_object_key,source_sha256,source_content_type,extracted_content,state)
          VALUES($1,'d','v','old','title','org/o/knowledge/d/v/source.md',$2,'text/markdown','unaltered source','failed')""", namespace, "a" * 64)
        records['old'] = {"status": "failed", "error_msg": "document 429f-4645 duplicate content"}
        assert await module._authoritative_build_state(rag, 'old') == ('failed', 'upstream_processing_failed', True)
        records['old'] = {"status": "failed", "error_msg": "HTTP status 429 rate limited"}
        assert await module._authoritative_build_state(rag, 'old') == ('failed', 'model_rate_limited', True)
        records['old'] = {"status": "failed", "error_msg": "Error code: 429 - provider response"}
        assert await module._authoritative_build_state(rag, 'old') == ('failed', 'model_rate_limited', True)
        records['old'] = {"status": "failed", "error_msg": "document 401abc duplicate content"}
        assert await module._authoritative_build_state(rag, 'old') == ('failed', 'upstream_processing_failed', True)
        records['old'] = {"status": "failed", "error_msg": "HTTP status 401 authentication failed"}
        assert await module._authoritative_build_state(rag, 'old') == ('failed', 'model_authentication_failed', True)
        records['old'] = {"status": "failed", "error_msg": "Error code: 401 - provider response"}
        assert await module._authoritative_build_state(rag, 'old') == ('failed', 'model_authentication_failed', True)
        await connection.execute(
            "UPDATE lightrag.fusion_document_versions SET error_code='model_authentication_failed' WHERE namespace=$1",
            namespace,
        )
        failed_row = await connection.fetchrow(
            "SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1",
            namespace,
        )
        assert module._record(failed_row)['error_code'] == 'model_authentication_failed'
        second = await connect()
        try:
            first, duplicate = await asyncio.gather(module._queue_retry(connection, rag, namespace, 'd', 'v'), module._queue_retry(second, rag, namespace, 'd', 'v'))
        finally:
            await second.close()
        row = first[0]
        assert first[0]['build_id'] == duplicate[0]['build_id'] != 'old'
        assert sorted([first[1], duplicate[1]]) == [False, True]
        assert row['version_id'] == 'v' and row['source_sha256'] == 'a' * 64
        payload = types.SimpleNamespace(version_id='v', source=types.SimpleNamespace(object_key=row['source_object_key']))
        await module._process_version(rag, namespace, 'd', payload, {'org_id': 'o'}, 'old')
        assert not inserts, 'obsolete generation must not run or overwrite accepted retry'
        await module._process_version(rag, namespace, 'd', payload, {'org_id': 'o'}, row['build_id'])
        current = await connection.fetchrow("SELECT * FROM lightrag.fusion_document_versions WHERE namespace=$1", namespace)
        assert current['state'] == 'ready' and current['serving_build_id'] == row['build_id']
        assert inserts == [('unaltered source', row['build_id'], row['source_object_key'])]
        assert records['old']['status'] == 'failed', 'failure history must remain'
        assert module._ready_row_for_chunk({'chunk_id': 'old-chunk', 'file_path': row['source_object_key'], 'full_doc_id': 'old'}, [current]) is None
        retry, accepted = await module._queue_retry(connection, rag, namespace, 'd', 'v')
        assert accepted and retry['serving_build_id'] == row['build_id']
        content_row = await module._serving_content_row(connection, namespace, 'd')
        content = {**module._record(content_row), 'text': content_row['extracted_content']}
        assert content['build_id'] == row['build_id']
        assert content['text'] == 'unaltered source'
        await module._process_version(rag, namespace, 'd', payload, {'org_id': 'o'}, retry['build_id'])
        assert deleted == [row['build_id']]
        # A processed flag alone cannot certify chunks belonging to another build.
        chunks[retry['build_id'] + '-chunk-0']['full_doc_id'] = 'wrong-owner'
        assert await module._authoritative_build_state(rag, retry['build_id'], row['source_object_key']) == ('failed', 'index_evidence_missing', True)
        chunks[retry['build_id'] + '-chunk-0']['full_doc_id'] = retry['build_id']
        chunks[retry['build_id'] + '-chunk-0']['file_path'] = 'org/o/wrong-source.md'
        assert await module._authoritative_build_state(rag, retry['build_id'], row['source_object_key']) == ('failed', 'index_evidence_missing', True)
        await connection.execute("""INSERT INTO lightrag.fusion_document_versions
          (namespace,document_id,version_id,build_id,state,created_at) VALUES($1,'d','newer','new-build','failed',now()+interval '1 second')""", namespace)
        try:
            await module._queue_retry(connection, rag, namespace, 'd', 'v')
        except module.HTTPException as error:
            assert error.status_code == 409
        else:
            raise AssertionError('obsolete version retry accepted')
        await connection.execute("""INSERT INTO lightrag.fusion_document_versions
          (namespace,document_id,version_id,build_id,serving_build_id,source_object_key,state)
          VALUES($1,'delete-me','v','attempt-build','serving-build','org/o/delete.md','failed')""", namespace)
        await module._delete_version_builds(rag, namespace, 'delete-me', 'v')
        deleted_row = await connection.fetchrow(
            "SELECT state, serving_build_id FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id='delete-me'",
            namespace,
        )
        assert dict(deleted_row) == {'state': 'deleted', 'serving_build_id': None}
        assert {'attempt-build', 'serving-build'} <= set(deleted)

        namespace_cleanup = namespace + '_cleanup'
        await connection.execute("""INSERT INTO lightrag.fusion_document_versions
          (namespace,document_id,version_id,build_id,serving_build_id,source_object_key,state)
          VALUES($1,'n','v','namespace-attempt','namespace-serving','org/o/n.md','failed')""", namespace_cleanup)
        await module._delete_namespace_builds(rag, namespace_cleanup)
        assert {'namespace-attempt', 'namespace-serving'} <= set(deleted)
        assert await connection.fetchval(
            'SELECT count(*) FROM lightrag.fusion_document_versions WHERE namespace=$1',
            namespace_cleanup,
        ) == 0
        interrupted_namespace = namespace + '_interrupted'
        for document_id, build_id, state in [
            ('interrupted', 'processed-build', 'indexing'),
            ('following', 'following-build', 'indexing'),
            ('failed-evidence', 'failed-evidence-build', 'failed'),
        ]:
            await connection.execute("""INSERT INTO lightrag.fusion_document_versions
              (namespace,document_id,version_id,build_id,title,source_object_key,source_sha256,source_content_type,state)
              VALUES($1,$2,'v',$3,'title',$4,$5,'text/markdown',$6)""",
              interrupted_namespace, document_id, build_id,
              f'org/o/knowledge/{document_id}.md', 'a' * 64, state)
        records['failed-evidence-build'] = {
            'status': 'processed',
            'chunks_list': ['failed-evidence-build-chunk-0'],
        }
        chunks['failed-evidence-build-chunk-0'] = {
            'full_doc_id': 'failed-evidence-build',
            'file_path': 'org/o/knowledge/failed-evidence.md',
            'content': 'already indexed',
        }
        close_worker_on_insert.add('processed-build')
        module._source_from_record = lambda row: types.SimpleNamespace(
            object_key=row['source_object_key']
        )
        module.BuildVersion = lambda **values: types.SimpleNamespace(**values)
        await module._resume_pending(rag, interrupted_namespace)
        recovered = await connection.fetch(
            "SELECT document_id,state,serving_build_id FROM lightrag.fusion_document_versions WHERE namespace=$1 ORDER BY document_id",
            interrupted_namespace,
        )
        assert [dict(row) for row in recovered] == [
            {'document_id': 'failed-evidence', 'state': 'ready', 'serving_build_id': 'failed-evidence-build'},
            {'document_id': 'following', 'state': 'ready', 'serving_build_id': 'following-build'},
            {'document_id': 'interrupted', 'state': 'ready', 'serving_build_id': 'processed-build'},
        ]
        assert all(item[1] != 'failed-evidence-build' for item in inserts)
        await connection.execute("""INSERT INTO lightrag.fusion_document_versions
          (namespace,document_id,version_id,build_id,title,source_object_key,source_sha256,source_content_type,state,created_at)
          VALUES($1,'guarded','old','guarded-old','title','org/o/knowledge/guarded.md',$2,'text/markdown','failed',now()),
                ($1,'guarded','new','guarded-new','title','org/o/knowledge/guarded.md',$2,'text/markdown','failed',now()+interval '1 second')""",
          interrupted_namespace, 'a' * 64)
        records['guarded-old'] = {'status': 'processed', 'chunks_list': ['guarded-old-chunk-0']}
        chunks['guarded-old-chunk-0'] = {
            'full_doc_id': 'guarded-old',
            'file_path': 'org/o/knowledge/guarded.md',
            'content': 'old',
        }
        await module._resume_pending(rag, interrupted_namespace)
        assert await connection.fetchval(
            "SELECT state FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id='guarded' AND version_id='old'",
            interrupted_namespace,
        ) == 'failed'
        print('retry SQL: concurrent idempotency, immutable source, serving content, stale worker/version, exact chunk provenance and locked dual-build deletion passed')
    finally:
        await connection.execute('DELETE FROM lightrag.fusion_document_versions WHERE namespace=$1', namespace)
        await connection.close()


if __name__ == '__main__':
    asyncio.run(main())
