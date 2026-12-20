#!/usr/bin/env python3
"""控制面单进程容器生命周期与零 Mem0 遗留验证。"""

from __future__ import annotations

import json
import os
import secrets
import shutil
import subprocess
import tempfile
import time
import unittest
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
IMAGE = os.environ.get("FUSION_CONTROL_PLANE_TEST_IMAGE", "fusion-control-plane:single-binary-test")


def docker(*args: str, check: bool = True) -> subprocess.CompletedProcess[str]:
    return subprocess.run(["docker", *args], text=True, capture_output=True, check=check)


class SingleBinaryContainerTests(unittest.TestCase):
    """验证控制面镜像以 tini PID 1 运行单二进制控制面且不含任何 Mem0 运行时。"""

    def setUp(self) -> None:
        if shutil.which("docker") is None:
            self.skipTest("docker 不可用")
        inspect = docker("image", "inspect", IMAGE, check=False)
        if inspect.returncode != 0:
            self.skipTest(f"测试镜像 {IMAGE} 未构建，跳过容器生命周期验证")
        self.name = "fusion-cp-container-" + secrets.token_hex(6)
        self.tmp = Path(tempfile.mkdtemp(prefix="fusion-cp-container-"))
        self.addCleanup(self.cleanup)

        stub = self.tmp / "fusion-control-plane"
        stub.write_text(
            "#!/bin/sh\n"
            "set -eu\n"
            "python3 -c '\n"
            "import http.server, json, os, signal, sys\n"
            "from pathlib import Path\n"
            "state = Path(\"/tmp/control-plane-state.json\")\n"
            "if not state.exists(): state.write_text(json.dumps({\"restarts\": 0}))\n"
            "class H(http.server.BaseHTTPRequestHandler):\n"
            "    def log_message(self, *a): pass\n"
            "    def do_GET(self):\n"
            "        if self.path == \"/healthz\":\n"
            "            body = json.dumps({\"ok\": True, \"schema\": \"fusion_agent_memory\"}).encode()\n"
            "            self.send_response(200); self.send_header(\"Content-Type\", \"application/json\"); self.end_headers(); self.wfile.write(body)\n"
            "        elif self.path == \"/proc-info\":\n"
            "            rows = []\n"
            "            for p in os.listdir(\"/proc\"):\n"
            "                if p.isdigit():\n"
            "                    try:\n"
            "                        raw = Path(f\"/proc/{p}/cmdline\").read_bytes().split(b\"\\0\")\n"
            "                        rows.append({\"pid\": int(p), \"argv0\": raw[0].decode() if raw else \"\"})\n"
            "                    except OSError: pass\n"
            "            body = json.dumps(rows).encode()\n"
            "            self.send_response(200); self.send_header(\"Content-Type\", \"application/json\"); self.end_headers(); self.wfile.write(body)\n"
            "        else:\n"
            "            self.send_response(404); self.end_headers()\n"
            "signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))\n"
            "http.server.ThreadingHTTPServer((\"0.0.0.0\", 8080), H).serve_forever()\n"
            "'\n",
            encoding="utf-8",
        )
        stub.chmod(0o755)

        docker(
            "run",
            "-d",
            "--name",
            self.name,
            "--read-only",
            "--tmpfs",
            "/tmp:rw,noexec=false",
            "-p",
            "127.0.0.1::8080",
            "--mount",
            f"type=bind,source={stub},target=/app/fusion-control-plane,readonly",
            IMAGE,
        )

    def cleanup(self) -> None:
        docker("rm", "-f", self.name, check=False)
        shutil.rmtree(self.tmp, ignore_errors=True)

    def endpoint(self) -> str:
        port_out = docker("port", self.name, "8080/tcp").stdout.strip().splitlines()[0]
        return "http://" + port_out.replace("0.0.0.0", "127.0.0.1")

    def wait_ready(self) -> None:
        base = self.endpoint()
        deadline = time.time() + 15
        while time.time() < deadline:
            try:
                with urllib.request.urlopen(f"{base}/healthz", timeout=1) as resp:
                    if resp.status == 200:
                        return
            except (urllib.error.URLError, OSError):
                time.sleep(0.2)
        self.fail("container failed to become healthy within 15s")

    def test_single_binary_entrypoint_without_mem0_artifacts(self) -> None:
        self.wait_ready()
        base = self.endpoint()
        with urllib.request.urlopen(f"{base}/proc-info", timeout=2) as resp:
            rows = json.loads(resp.read().decode("utf-8"))
        pid1 = next((row for row in rows if row["pid"] == 1), None)
        self.assertIsNotNone(pid1)
        self.assertEqual(pid1["argv0"], "/usr/bin/tini")

        check_absent = docker(
            "exec",
            self.name,
            "sh",
            "-c",
            "test ! -e /opt/fusion-mem0 && test ! -e /app/supervisor.py && test ! -e /etc/fusion/mem0",
            check=False,
        )
        self.assertEqual(check_absent.returncode, 0, check_absent.stderr)

        docker("restart", self.name)
        self.wait_ready()


if __name__ == "__main__":
    unittest.main()
