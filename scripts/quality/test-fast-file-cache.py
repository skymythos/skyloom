"""验证跨 worktree 共享确定性规则文件缓存的命中、修改失效与规则变更失效。"""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))
import fast_file_cache  # noqa: E402


class FastFileCacheTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-rule-cache-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve() / "main"
        self.wt = Path(self.temp.name).resolve() / "wt2"
        self.root.mkdir(parents=True)
        for args in (
            ["init", "--quiet"],
            ["config", "user.name", "Cache Test"],
            ["config", "user.email", "cache@example.invalid"],
        ):
            subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)
        (self.root / "rule.py").write_text("RULE_V = 1\n")
        (self.root / "a.go").write_text("package a\n")
        subprocess.run(["git", "add", "."], cwd=self.root, check=True, capture_output=True)
        subprocess.run(["git", "commit", "--quiet", "-m", "init"], cwd=self.root, check=True, capture_output=True)
        subprocess.run(["git", "worktree", "add", "--quiet", "--detach", str(self.wt)], cwd=self.root, check=True, capture_output=True)

    def test_cross_worktree_hit_and_invalidation(self):
        rule_file = self.root / "rule.py"
        _, tracked_main, _, _ = fast_file_cache.git_file_fingerprints(self.root, ("*.go",))
        c1 = fast_file_cache.RuleFileCache(self.root, "demo", [rule_file])
        self.assertFalse(c1.get("a.go", tracked_main["a.go"])[0])
        c1.set("a.go", tracked_main["a.go"], ["ok"])
        c1.save()

        # 关联 worktree 复用主仓写入的共享缓存
        _, tracked_wt, _, _ = fast_file_cache.git_file_fingerprints(self.wt, ("*.go",))
        self.assertEqual(tracked_wt["a.go"], tracked_main["a.go"])
        c2 = fast_file_cache.RuleFileCache(self.wt, "demo", [rule_file])
        hit, val = c2.get("a.go", tracked_wt["a.go"])
        self.assertTrue(hit)
        self.assertEqual(val, ["ok"])

        # 修改关联 worktree 的文件后，clean tracked 集合立即排除该文件并产生新内容哈希
        (self.wt / "a.go").write_text("package changed\n")
        _, tracked_wt2, dirty_wt2, _ = fast_file_cache.git_file_fingerprints(self.wt, ("*.go",))
        self.assertNotIn("a.go", tracked_wt2)
        self.assertIn("a.go", dirty_wt2)
        new_sha = fast_file_cache.content_sha1((self.wt / "a.go").read_bytes())
        self.assertFalse(c2.get("a.go", new_sha)[0])

        # 规则脚本变更后自动切换到新缓存键，不复用旧结果
        rule_file.write_text("RULE_V = 2\n")
        c3 = fast_file_cache.RuleFileCache(self.root, "demo", [rule_file])
        self.assertFalse(c3.get("a.go", tracked_main["a.go"])[0])


if __name__ == "__main__":
    unittest.main()
