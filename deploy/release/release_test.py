#!/usr/bin/env python3
"""发布回归：真实 Git/Helm 打包，GitHub 仅使用本地替身，不访问云或发布。"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
TAG = "v1.2.3-rc.1"
REFS = {name: f"ghcr.io/skymythos/skyloom-{name}@sha256:" + digit * 64
        for name, digit in [("toolchain", "1"), ("control-plane", "2"), ("runtime", "3")]}


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.repo = self.base / "repo"
        (self.repo / "deploy/release").mkdir(parents=True)
        shutil.copy(ROOT / "deploy/release/release.py", self.repo / "deploy/release")
        shutil.copytree(ROOT / "deploy/helm/fusion-harness", self.repo / "deploy/helm/fusion-harness")
        (self.repo / "source.txt").write_text("committed source\n")
        self.script = self.repo / "deploy/release/release.py"
        self.output = self.base / "assets"
        self.env = dict(os.environ, GITHUB_REPOSITORY="example/fusion", GITHUB_RUN_ID="123",
                        GITHUB_RUN_ATTEMPT="1", GH_TOKEN="secret-must-not-be-logged",
                        GH_LOG=str(self.base / "gh.log"), GIT_CONFIG_NOSYSTEM="1")
        self.git("init", "-q")
        self.git("add", ".")
        self.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
        self.git("tag", TAG)
        self.commit = self.git("rev-parse", "HEAD").stdout.strip()
        self.env["REMOTE_COMMIT"] = self.commit
        bin_dir = self.base / "bin"
        bin_dir.mkdir()
        mock = bin_dir / "gh"
        mock.write_text('''#!/usr/bin/env python3
import json, os, sys
args = sys.argv[1:]
with open(os.environ["GH_LOG"], "a") as log:
    log.write(json.dumps(args) + "\\n")
if args[0] == "api":
    if any("/commits/" in arg for arg in args):
        moved = os.environ.get("MOVE_AFTER_UPLOAD") and os.path.exists(os.environ["GH_LOG"] + ".uploaded")
        print("0" * 40 if moved else os.environ["REMOTE_COMMIT"])
    elif os.environ.get("RELEASE_EXISTS") == "1":
        print("123")
    elif os.environ.get("API_STATUS"):
        print("gh: error (HTTP " + os.environ["API_STATUS"] + ")", file=sys.stderr)
        sys.exit(1)
elif args[1] == os.environ.get("GH_FAIL"):
    print(os.environ["GH_TOKEN"], file=sys.stderr)
    sys.exit(7)
elif args[1] == "upload":
    open(os.environ["GH_LOG"] + ".uploaded", "w").close()
''')
        mock.chmod(0o755)
        self.env["PATH"] = str(bin_dir) + os.pathsep + self.env["PATH"]

    def git(self, *args):
        return subprocess.run(["git", "-C", str(self.repo), *args], check=True,
                              text=True, capture_output=True, env=self.env)

    def invoke(self, command, *args, tag=TAG):
        return subprocess.run([str(self.script), command, "--tag", tag,
                               "--output", str(self.output), *args], cwd=self.repo,
                              text=True, capture_output=True, env=self.env)

    def package(self, **kwargs):
        return self.invoke("package", "--toolchain", REFS["toolchain"], "--control-plane",
                           REFS["control-plane"], "--runtime", REFS["runtime"], **kwargs)

    def packaged(self):
        result = self.package()
        self.assertEqual(result.returncode, 0, result.stderr)

    def calls(self):
        log = Path(self.env["GH_LOG"])
        return [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []

    def test_real_chart_source_images_and_checksums(self):
        self.packaged()
        chart = self.output / "fusion-harness-1.2.3-rc.1.tgz"
        with tarfile.open(chart) as archive:
            data = archive.extractfile("fusion-harness/Chart.yaml").read().decode()
            self.assertIn("version: 1.2.3-rc.1", data)
            self.assertIn("appVersion: v1.2.3-rc.1", data)
        with tarfile.open(self.output / f"fusion-source-{TAG}.tar.gz") as archive:
            self.assertEqual(archive.extractfile(f"fusion-{TAG}/source.txt").read(), b"committed source\n")
        provenance = json.loads((self.output / "provenance.json").read_text())
        self.assertEqual(provenance["commit"], self.commit)
        self.assertEqual(provenance["workflowRun"], "123")
        self.assertEqual(provenance["images"]["runtime"], REFS["runtime"])
        self.assertIn("controlPlane=" + REFS["control-plane"], (self.output / "images.env").read_text())
        self.assertIn("  runtime: " + REFS["runtime"], (self.output / "images.yaml").read_text())
        sums = (self.output / "SHA256SUMS").read_text().splitlines()
        self.assertEqual(len(sums), 5)
        for line in sums:
            digest, name = line.split("  ")
            self.assertEqual(hashlib.sha256((self.output / name).read_bytes()).hexdigest(), digest)
        self.assertFalse(self.calls())

    def test_tag_must_match_checkout_and_allow_annotated_tags(self):
        self.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                 "tag", "-am", "release", "v2.0.0")
        self.assertEqual(self.invoke("validate", tag="v2.0.0").returncode, 0)
        (self.repo / "source.txt").write_text("new commit\n")
        self.git("add", ".")
        self.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "other")
        self.assertNotEqual(self.package().returncode, 0)
        self.assertFalse(self.output.exists())

    def test_rejects_unsafe_tags_and_invalid_repositories(self):
        for tag in ["v1;touch pwned", "$(touch pwned)", "../v1.2.3", "v1.2.3\nextra", "v1", "v01.2.3"]:
            self.assertNotEqual(self.invoke("validate", tag=tag).returncode, 0, tag)
        self.env["GITHUB_REPOSITORY"] = "example/repo;touch pwned"
        self.assertNotEqual(self.package().returncode, 0)
        self.assertFalse((self.repo / "pwned").exists())

    def test_rejects_mutable_or_wrong_image_roles(self):
        for ref in ["ghcr.io/skymythos/skyloom-runtime:latest", REFS["toolchain"],
                    REFS["runtime"] + "\nextra"]:
            result = self.invoke("package", "--toolchain", REFS["toolchain"], "--control-plane",
                                 REFS["control-plane"], "--runtime", ref)
            self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.output.exists())

    def test_ignored_private_chart_files_are_not_packaged(self):
        relative = "deploy/helm/fusion-harness/private-site.yaml"
        (self.repo / ".git/info/exclude").write_text(relative + "\n")
        (self.repo / relative).write_text("secret-must-not-be-packaged\n")
        self.packaged()
        for name in ["fusion-harness-1.2.3-rc.1.tgz", f"fusion-source-{TAG}.tar.gz"]:
            with tarfile.open(self.output / name) as archive:
                self.assertFalse(any(path.endswith("private-site.yaml") for path in archive.getnames()))

    def test_chart_symlinks_are_rejected_without_reading_targets(self):
        outside = self.base / "private.yaml"
        outside.write_text("secret-must-not-be-packaged\n")
        (self.repo / "deploy/helm/fusion-harness/private.yaml").symlink_to(outside)
        self.git("add", ".")
        self.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "symlink")
        self.git("tag", "-f", TAG)
        self.assertNotEqual(self.package().returncode, 0)
        self.assertFalse(list(self.output.glob("*.tgz")))
        self.assertFalse(self.calls())

    def test_rejects_dirty_source_and_existing_output(self):
        (self.repo / "private.yaml").write_text("secret\n")
        self.assertNotEqual(self.package().returncode, 0)
        (self.repo / "private.yaml").unlink()
        self.packaged()
        before = (self.output / "SHA256SUMS").read_bytes()
        self.assertNotEqual(self.package().returncode, 0)
        self.assertEqual((self.output / "SHA256SUMS").read_bytes(), before)

    def test_publish_is_draft_then_upload_then_public(self):
        self.packaged()
        result = self.invoke("publish")
        self.assertEqual(result.returncode, 0, result.stderr)
        mutations = [args for args in self.calls() if args[0] == "release"]
        self.assertEqual([args[1] for args in mutations], ["create", "upload", "edit"])
        self.assertIn("--draft", mutations[0])
        self.assertIn("--verify-tag", mutations[0])
        self.assertIn("--prerelease", mutations[0])
        self.assertIn(f"Skyloom {TAG}", mutations[0])
        self.assertTrue(any("--paginate" in args for args in self.calls()))
        self.assertIn("--draft=false", mutations[2])
        self.assertNotIn("--clobber", mutations[1])
        self.assertEqual(sum(str(self.output) in arg for arg in mutations[1]), 6)
        self.assertNotIn(self.env["GH_TOKEN"], result.stdout + result.stderr)

    def test_existing_release_or_unknown_api_failure_never_mutates(self):
        self.packaged()
        for env in [{"RELEASE_EXISTS": "1"}, {"API_STATUS": "403"}, {"API_STATUS": "500"}]:
            original = self.env.copy()
            self.env.update(env)
            self.assertNotEqual(self.invoke("publish").returncode, 0)
            self.env = original
        self.assertFalse(any(args[0] == "release" for args in self.calls()))

    def test_create_or_upload_failure_never_publishes_and_hides_secrets(self):
        self.packaged()
        for failure in ["create", "upload"]:
            self.env["GH_FAIL"] = failure
            result = self.invoke("publish")
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn(self.env["GH_TOKEN"], result.stdout + result.stderr)
        self.assertFalse(any(args[:2] == ["release", "edit"] for args in self.calls()))

    def test_moved_remote_tag_never_creates_release(self):
        self.packaged()
        self.env["REMOTE_COMMIT"] = "0" * 40
        self.assertNotEqual(self.invoke("publish").returncode, 0)
        self.assertFalse(any(args[0] == "release" for args in self.calls()))

    def test_remote_tag_move_after_upload_leaves_draft(self):
        self.packaged()
        self.env["MOVE_AFTER_UPLOAD"] = "1"
        self.assertNotEqual(self.invoke("publish").returncode, 0)
        self.assertTrue(any(args[:2] == ["release", "upload"] for args in self.calls()))
        self.assertFalse(any(args[:2] == ["release", "edit"] for args in self.calls()))

    def test_extra_assets_and_symlinks_never_call_github(self):
        self.packaged()
        extra = self.output / "private.yaml"
        extra.write_text("must not be uploaded\n")
        self.assertNotEqual(self.invoke("publish").returncode, 0)
        extra.unlink()
        image_file = self.output / "images.env"
        outside = self.base / "images.env"
        image_file.rename(outside)
        image_file.symlink_to(outside)
        self.assertNotEqual(self.invoke("publish").returncode, 0)
        self.assertFalse(self.calls())

    def test_incomplete_or_tampered_assets_never_call_github(self):
        self.packaged()
        image_file = self.output / "images.env"
        original = image_file.read_bytes()
        image_file.write_text("tampered\n")
        self.assertNotEqual(self.invoke("publish").returncode, 0)
        image_file.write_bytes(original)
        (self.output / "provenance.json").unlink()
        self.assertNotEqual(self.invoke("publish").returncode, 0)
        self.assertFalse(self.calls())


if __name__ == "__main__":
    unittest.main()
