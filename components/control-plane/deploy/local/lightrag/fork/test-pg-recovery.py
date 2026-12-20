#!/usr/bin/env python3
"""Run against the isolated smoke PostgreSQL instance to prove restart recovery."""

import asyncio
import os
import uuid

import asyncpg


async def connect():
    return await asyncpg.connect(
        host=os.environ["POSTGRES_HOST"], port=int(os.environ.get("POSTGRES_PORT", "5432")),
        database=os.environ.get("POSTGRES_DATABASE", "fusion"), user=os.environ["POSTGRES_USER"],
        password=os.environ["POSTGRES_PASSWORD"], server_settings={"search_path": "lightrag,public"},
    )


async def main():
    namespace = "kb_" + "a" * 32
    document_id = "smoke-" + uuid.uuid4().hex
    first = await connect()
    try:
        await first.execute("""
          CREATE TABLE IF NOT EXISTS lightrag.fusion_document_versions (
            namespace text NOT NULL, document_id text NOT NULL, version_id text NOT NULL, build_id text NOT NULL,
            title text, source_object_key text NOT NULL, source_sha256 char(64) NOT NULL, source_content_type text NOT NULL,
            extracted_content text NOT NULL, previous_version_id text, state text NOT NULL, error_code text,
            created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
            PRIMARY KEY(namespace,document_id,version_id)
          )
        """)
        await first.execute("""
          INSERT INTO lightrag.fusion_document_versions
          (namespace,document_id,version_id,build_id,source_object_key,source_sha256,source_content_type,extracted_content,state)
          VALUES($1,$2,'v1','build-1','org/org_123/knowledge/smoke.txt',$3,'text/plain','restart durable content','ready')
        """, namespace, document_id, "a" * 64)
    finally:
        await first.close()
    second = await connect()
    try:
        row = await second.fetchrow("SELECT extracted_content,state FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2", namespace, document_id)
        assert row and row["extracted_content"] == "restart durable content" and row["state"] == "ready"
        await second.execute("DELETE FROM lightrag.fusion_document_versions WHERE namespace=$1 AND document_id=$2", namespace, document_id)
    finally:
        await second.close()
    print("PostgreSQL version metadata restart-recovery smoke passed")


asyncio.run(main())
