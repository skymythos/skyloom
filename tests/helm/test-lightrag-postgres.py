#!/usr/bin/env python3
"""在独立、无网络的临时容器内验证 LightRAG SQL；不访问现有数据库。"""
import argparse
import os
from pathlib import Path
import secrets
import subprocess
import time

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--image', default='pgvector/pgvector:pg16', help='必须已在本地；不自动拉取镜像')
args = parser.parse_args()
name = 'fusion-helm-pg-test-' + secrets.token_hex(6)
admin = secrets.token_urlsafe(32)
password = secrets.token_urlsafe(20) + "'\\:$ +"
env = dict(os.environ, POSTGRES_PASSWORD=admin)
bootstrap = (Path(__file__).resolve().parents[2] / 'deploy/helm/fusion-harness/files/lightrag/bootstrap.sql').read_text()

def run(command, **kw):
    return subprocess.run(command, capture_output=True, text=True, **kw)

def execute(sql, user='fusion', passwd=None, check=True):
    child = dict(os.environ, PGPASSWORD=passwd or admin, LIGHTRAG_POSTGRES_PASSWORD=password)
    result = run(['docker', 'exec', '-i', '-e', 'PGPASSWORD', '-e', 'LIGHTRAG_POSTGRES_PASSWORD', name,
                  'psql', '-X', '-h127.0.0.1', '-U', user, '-d', 'fusion', '-v', 'ON_ERROR_STOP=1', '-At'],
                 input=sql, env=child)
    if check and result.returncode:
        raise RuntimeError('临时数据库 SQL 验证失败（不输出可能含凭据的数据库错误）')
    return result

created = False
try:
    result = run(['docker', 'run', '--pull=never', '-d', '--network=none', '--name', name,
                  '-e', 'POSTGRES_PASSWORD', '-e', 'POSTGRES_USER=fusion', '-e', 'POSTGRES_DB=fusion', args.image], env=env)
    if result.returncode:
        raise RuntimeError('无法创建临时 PG 容器，请先准备指定的本地镜像')
    created = True
    for _ in range(60):
        ready = run(['docker', 'exec', name, 'pg_isready', '-h127.0.0.1', '-Ufusion', '-dfusion'])
        if ready.returncode == 0:
            break
        time.sleep(1)
    else:
        raise RuntimeError('临时 PG 未在 60 秒内就绪')
    # 镜像的默认 loopback HBA 可能是 trust；测试必须真正验证密码。
    configured = run(['docker', 'exec', name, 'sh', '-ec',
                      'printf "%s\\n" "host all all 127.0.0.1/32 scram-sha-256" "local all all trust" > "$PGDATA/pg_hba.conf"'])
    if configured.returncode:
        raise RuntimeError('无法为临时 PG 配置密码验证')
    execute('SELECT pg_reload_conf();')
    time.sleep(0.2)
    execute(bootstrap)
    assert execute('SELECT current_schema();', 'lightrag', password).stdout.strip() == 'lightrag'
    execute('CREATE TABLE lightrag.helm_probe (id integer);', 'lightrag', password)
    assert execute('CREATE TABLE public.helm_denied (id integer);', 'lightrag', password, check=False).returncode != 0
    assert execute("SELECT extversion FROM pg_extension WHERE extname='vector';", 'lightrag', password).stdout.strip()
    previous = password
    password = secrets.token_urlsafe(32)
    execute(bootstrap)
    assert execute('SELECT 1;', 'lightrag', password).stdout.strip() == '1'
    assert execute('SELECT 1;', 'lightrag', previous, check=False).returncode != 0
    assert execute("SELECT to_regclass('lightrag.helm_probe');", 'lightrag', password).stdout.strip()
    print('LightRAG SQL 验证通过：创建、受限 schema、vector、特殊字符密码、重复执行、密码轮换和原数据保留。镜像：' + args.image)
finally:
    if created:
        cleanup = run(['docker', 'rm', '-fv', name])
        if cleanup.returncode:
            raise RuntimeError('临时测试容器清理失败：' + name)
