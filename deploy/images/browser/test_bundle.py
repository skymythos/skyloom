"""Exercise build-time browser verification with actual ZIP files and no network."""

import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import stat
import tempfile
import unittest
from unittest.mock import patch
import zipfile


SPEC = importlib.util.spec_from_file_location("browser_bundle", Path(__file__).with_name("bundle.py"))
bundle = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(bundle)


def archive_bytes(entries):
    content = io.BytesIO()
    with zipfile.ZipFile(content, "w") as archive:
        for name, mode in entries:
            member = zipfile.ZipInfo(name)
            member.create_system = 3
            member.external_attr = mode << 16
            archive.writestr(member, b"browser-fixture")
    return content.getvalue()


class BrowserBundleTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.destination = self.root / "bundled"
        self.manifest_path = self.root / "manifest.json"

    def install(self, body, **overrides):
        platform = {
            "url": "https://browser.test/pinned.zip",
            "size": len(body),
            "sha256": hashlib.sha256(body).hexdigest(),
            "directory": "chrome-test",
        }
        platform.update(overrides)
        manifest = {"version": "test-version", "platforms": {"amd64": platform}}
        self.manifest_path.write_text(json.dumps(manifest), encoding="utf-8")
        with patch.object(bundle.urllib.request, "urlopen", return_value=io.BytesIO(body)) as download:
            bundle.install(str(self.manifest_path), "amd64", str(self.destination))
            self.assertEqual(download.call_count, 1)

    def assert_unpublished(self):
        self.assertFalse((self.destination / "installed.json").exists())
        self.assertFalse((self.destination / "cache/chrome-test").exists())
        self.assertEqual(list(self.destination.glob(".browser-bundle-*")), [])

    def test_verified_archive_is_readable_under_private_umask(self):
        body = archive_bytes([
            ("chrome-test/chrome", stat.S_IFREG | 0o755),
            ("chrome-test/locales/zh-CN.pak", stat.S_IFREG | 0o600),
        ])
        previous = os.umask(0o077)
        try:
            self.install(body)
        finally:
            os.umask(previous)
        receipt = json.loads((self.destination / "installed.json").read_text())
        self.assertEqual(receipt, {"version": "test-version", "sha256": hashlib.sha256(body).hexdigest()})
        for path, mode in [
            (self.destination, 0o755),
            (self.destination / "cache", 0o755),
            (self.destination / "cache/chrome-test/locales", 0o755),
            (self.destination / "cache/chrome-test/chrome", 0o755),
            (self.destination / "cache/chrome-test/locales/zh-CN.pak", 0o644),
            (self.destination / "installed.json", 0o644),
        ]:
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), mode, str(path))
        self.assertEqual(list(self.destination.glob(".browser-bundle-*")), [])
        self.assertEqual(list(self.destination.rglob("*.zip")), [])

    def test_size_and_digest_failures_never_publish_a_receipt(self):
        body = archive_bytes([("chrome-test/chrome", stat.S_IFREG | 0o755)])
        for overrides in [{"size": len(body) - 1}, {"size": len(body) + 1}, {"sha256": "0" * 64}]:
            with self.subTest(overrides=overrides):
                with self.assertRaises(RuntimeError):
                    self.install(body, **overrides)
                self.assert_unpublished()

    def test_unsafe_and_incomplete_archives_are_rejected(self):
        for name, mode in [
            ("../escape", stat.S_IFREG | 0o755),
            ("/escape", stat.S_IFREG | 0o755),
            ("chrome-test/../escape", stat.S_IFREG | 0o755),
            ("chrome-test/chrome", stat.S_IFLNK | 0o777),
            ("chrome-test/chrome", stat.S_IFIFO | 0o755),
            ("chrome-test/chrome", stat.S_IFREG | 0o644),
            ("chrome-test/missing", stat.S_IFREG | 0o755),
        ]:
            with self.subTest(name=name, mode=mode):
                with self.assertRaises(RuntimeError):
                    self.install(archive_bytes([(name, mode)]))
                self.assert_unpublished()
        self.assertFalse((self.root / "escape").exists())

    def test_extraction_budget_is_enforced_before_publication(self):
        with patch.object(bundle, "MAX_EXTRACTED_BYTES", 3):
            with self.assertRaises(RuntimeError):
                self.install(archive_bytes([("chrome-test/chrome", stat.S_IFREG | 0o755)]))
        self.assert_unpublished()

    def test_unsupported_architecture_never_downloads(self):
        self.manifest_path.write_text('{"version":"test","platforms":{}}', encoding="utf-8")
        with patch.object(bundle.urllib.request, "urlopen") as download:
            with self.assertRaisesRegex(RuntimeError, "unsupported browser architecture"):
                bundle.install(str(self.manifest_path), "unknown", str(self.destination))
            download.assert_not_called()
        self.assert_unpublished()

    def test_build_mirror_preserves_pinned_release_path(self):
        origin = "https://storage.googleapis.com/chrome-for-testing-public/153.0.8010.12/linux64/chrome-linux64.zip"
        with patch.dict(os.environ, {"FUSION_BROWSER_DOWNLOAD_BASE_URL": "https://mirror.test/chrome/"}):
            self.assertEqual(bundle.archive_url(origin), "https://mirror.test/chrome/153.0.8010.12/linux64/chrome-linux64.zip")
            body = archive_bytes([("chrome-test/chrome", stat.S_IFREG | 0o755)])
            with self.assertRaisesRegex(RuntimeError, "SHA256 mismatch"):
                self.install(body, url=origin, sha256="0" * 64)
            self.assert_unpublished()

    def test_build_mirror_rejects_credentials_and_unsafe_origins(self):
        for origin in ("http://mirror.test", "https://user:secret@mirror.test", "https://mirror.test?token=secret", "https://mirror.test#fragment"):
            with self.subTest(origin=origin), patch.dict(os.environ, {"FUSION_BROWSER_DOWNLOAD_BASE_URL": origin}):
                with self.assertRaises(RuntimeError):
                    bundle.archive_url("https://storage.googleapis.com/chrome-for-testing-public/version/file.zip")


if __name__ == "__main__":
    unittest.main()
