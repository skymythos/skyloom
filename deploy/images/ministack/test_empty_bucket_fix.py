import importlib.util
import contextlib
import io
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("apply-empty-bucket-fix.py")
SPEC = importlib.util.spec_from_file_location("ministack_fix", SCRIPT)
FIX = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(FIX)
SOURCE = '''def _load_persisted_account(account_id, account_path):
    for bucket_name in os.listdir(account_path):
        bucket_path = os.path.join(account_path, bucket_name)
        if os.path.isdir(bucket_path):
            _load_persisted_bucket(account_id, bucket_name, bucket_path)


def _load_persisted_bucket(account_id, bucket_name, bucket_path):
    """Restore account-scoped bucket data."""
    # Skip empty directories (may be leftover from layout migration)
    has_files = any(
        not f.endswith(".meta.json") for _, _, files in os.walk(bucket_path) for f in files
    )
    if not has_files and not os.listdir(bucket_path):
        return
    scoped_key = (account_id, bucket_name)
    buckets[scoped_key] = {"objects": {}}
'''


class PatchTests(unittest.TestCase):
    def test_empty_bucket_reaches_original_account_scoped_restore(self):
        import os
        with tempfile.TemporaryDirectory() as path:
            (Path(path) / "empty").mkdir()
            namespace = {"os": os, "buckets": {}}
            exec(compile(FIX.patch_source(SOURCE), "fixture", "exec"), namespace)
            namespace["_load_persisted_account"]("account-a", path)
            self.assertEqual(namespace["buckets"], {("account-a", "empty"): {"objects": {}}})

    def test_legacy_empty_migration_directory_still_does_not_create_bucket(self):
        import os
        with tempfile.TemporaryDirectory() as path:
            namespace = {"os": os, "buckets": {}}
            exec(compile(FIX.patch_source(SOURCE), "fixture", "exec"), namespace)
            namespace["_load_persisted_bucket"]("000000000000", "legacy-orphan", path)
            self.assertEqual(namespace["buckets"], {})

    def test_unknown_duplicate_or_misplaced_upstream_block_is_rejected(self):
        outside = SOURCE.replace("_load_persisted_bucket", "other_function")
        misplaced = outside + "\ndef _load_persisted_bucket(a, b, c):\n    pass\n"
        missing_call = SOURCE.replace("            _load_persisted_bucket(", "            other(")
        for source in ("", SOURCE + SOURCE, outside, misplaced, missing_call, SOURCE + "\ninvalid syntax !"):
            with self.subTest(source=source[:50]), self.assertRaises(ValueError):
                FIX.patch_source(source)

    def test_patch_preserves_other_source_newlines_and_permissions(self):
        for newline in ("\n", "\r\n"):
            with self.subTest(newline=repr(newline)), tempfile.TemporaryDirectory() as temp:
                path = Path(temp) / "s3.py"
                original = ("# untouched header\n" + SOURCE + "\ndef untouched():\n    return 42\n").replace("\n", newline)
                path.write_bytes(original.encode())
                path.chmod(0o640)
                FIX.apply_patch(path)
                result = path.read_bytes().decode()
                self.assertTrue(result.startswith("# untouched header" + newline))
                self.assertTrue(result.endswith("def untouched():" + newline + "    return 42" + newline))
                self.assertIn("restore_empty=True)", result)
                self.assertIn("restore_empty=False):", result)
                self.assertEqual(path.stat().st_mode & 0o777, 0o640)
                with self.assertRaises(ValueError):
                    FIX.apply_patch(path)

    def test_cli_failure_leaves_unknown_file_unchanged(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "s3.py"
            path.write_text("# unsupported upstream\n")
            result = subprocess.run([sys.executable, str(SCRIPT), str(path)], capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(path.read_text(), "# unsupported upstream\n")

    def test_cli_main_success_and_failure_exit_contract(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "s3.py"
            path.write_text(SOURCE)
            with patch.object(sys, "argv", [str(SCRIPT), str(path)]):
                FIX.main()
                with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as caught:
                    FIX.main()
            self.assertEqual(caught.exception.code, 1)


if __name__ == "__main__":
    unittest.main()
