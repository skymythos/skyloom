#!/usr/bin/env python3
"""离线验证 Embedding 模型缓存、SHA 校验和断点续传回退。"""
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[2]
ROOT = REPO_ROOT / 'deploy' / 'helm'
SEEDER = ROOT / "fusion-harness/files/embedding/seed-model.sh"


class EmbeddingSeedTests(unittest.TestCase):
    def run_seeder(self, directory, body, expected, *, partial=None, reject_resume=False):
        with tempfile.TemporaryDirectory() as temp:
            temp_path = Path(temp)
            bin_path = temp_path / "bin"
            bin_path.mkdir()
            body_path = temp_path / "body"
            body_path.write_bytes(body)
            log_path = temp_path / "curl.log"
            curl = bin_path / "curl"
            curl.write_text("""#!/bin/sh
set -eu
output=
mode=full
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--continue-at" ]; then mode=resume; shift 2; continue; fi
  if [ "$1" = "--output" ]; then output=$2; shift 2; continue; fi
  shift
done
printf '%s\\n' "$mode" >> "$CURL_LOG"
if [ "$mode" = resume ] && [ "${CURL_REJECT_RESUME:-0}" = 1 ]; then exit 33; fi
cp "$CURL_BODY_FILE" "$output"
""")
            curl.chmod(0o755)
            model_path = directory / "bge-m3-q8_0.gguf"
            partial_path = Path(str(model_path) + ".part")
            if partial is not None:
                partial_path.write_bytes(partial)
            env = dict(
                os.environ,
                PATH=str(bin_path) + os.pathsep + os.environ["PATH"],
                MODEL_DIRECTORY=str(directory),
                MODEL_FILE=model_path.name,
                MODEL_URL="https://fixture.invalid/bge-m3.gguf",
                MODEL_SHA256=hashlib.sha256(expected).hexdigest(),
                CURL_BODY_FILE=str(body_path),
                CURL_LOG=str(log_path),
                CURL_REJECT_RESUME="1" if reject_resume else "0",
            )
            result = subprocess.run(["sh", str(SEEDER)], env=env, capture_output=True, text=True)
            calls = log_path.read_text().splitlines() if log_path.exists() else []
            return result, model_path, partial_path, calls

    def test_valid_model_cache_skips_curl(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            expected = b"valid-model"
            (directory / "bge-m3-q8_0.gguf").write_bytes(expected)
            result, model_path, partial_path, calls = self.run_seeder(directory, b"unused", expected)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(model_path.read_bytes(), expected)
            self.assertFalse(partial_path.exists())
            self.assertEqual(calls, [])

    def test_first_download_verifies_and_promotes_model(self):
        with tempfile.TemporaryDirectory() as temp:
            expected = b"first-download"
            result, model_path, partial_path, calls = self.run_seeder(Path(temp), expected, expected)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(model_path.read_bytes(), expected)
            self.assertFalse(partial_path.exists())
            self.assertEqual(calls, ["full"])

    def test_bad_sha_removes_partial_and_next_run_recovers(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            expected = b"expected-model"
            result, _, partial_path, calls = self.run_seeder(directory, b"wrong-model", expected)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("SHA-256 does not match", result.stderr)
            self.assertEqual(calls, ["full"])
            self.assertFalse(partial_path.exists(), "坏校验缓存不得阻塞后续下载")
            result, model_path, partial_path, calls = self.run_seeder(directory, expected, expected)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(model_path.read_bytes(), expected)
            self.assertFalse(partial_path.exists())
            self.assertEqual(calls, ["full"])

    def test_rejected_resume_discards_partial_and_retries_full_download(self):
        with tempfile.TemporaryDirectory() as temp:
            expected = b"resumed-model"
            result, model_path, partial_path, calls = self.run_seeder(
                Path(temp), expected, expected, partial=b"partial", reject_resume=True
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(calls, ["resume", "full"])
            self.assertEqual(model_path.read_bytes(), expected)
            self.assertFalse(partial_path.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
