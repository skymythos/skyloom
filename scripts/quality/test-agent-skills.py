"""验证仓库 Skill 布局，不依赖本机全局 Skill 或已移除的 submodule。"""

from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


SOURCE = Path(__file__).parents[1] / "check-agent-skills.sh"


class AgentSkillsTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-agent-skills-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        subprocess.run(["git", "init", "--quiet", str(self.root)], check=True)
        (self.root / "scripts").mkdir()
        shutil.copyfile(SOURCE, self.root / "scripts/check-agent-skills.sh")

    def write(self, name, content=""):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)

    def link(self, name, target):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.symlink_to(target)

    def check(self, expected=0, message=""):
        result = subprocess.run(
            ["bash", "scripts/check-agent-skills.sh"], cwd=self.root,
            capture_output=True, text=True,
        )
        self.assertEqual(result.returncode, expected, result.stdout + result.stderr)
        self.assertIn(message, result.stderr)

    def test_empty_repository_does_not_require_shared_submodule(self):
        self.check()

    def test_project_skill_and_agent_links_resolve_without_shared_submodule(self):
        self.write(".agents/skills/project/SKILL.md", "# Project skill\n")
        self.write(".agents/agents/reviewer.md", "# Reviewer\n")
        self.link(".claude/skills/project", "../../.agents/skills/project")
        self.link(".claude/agents/reviewer.md", "../../.agents/agents/reviewer.md")
        self.check()

    def test_project_skill_requires_body(self):
        self.write(".agents/skills/project/README.md", "# Missing body\n")
        self.check(1, "缺少 SKILL.md 或链接已断")

    def test_broken_project_skill_link_is_rejected(self):
        self.link(".agents/skills/shared", "../shared/skills/missing")
        self.check(1, "缺少 SKILL.md 或链接已断")

    def test_claude_skill_requires_symlink(self):
        self.write(".claude/skills/project/SKILL.md", "# Duplicated body\n")
        self.check(1, "是真实文件或目录")

    def test_claude_link_cannot_point_outside_agents(self):
        self.write("outside/SKILL.md", "# Outside\n")
        self.link(".claude/skills/project", "../../outside")
        self.check(1, "没有指向 .agents/")

    def test_broken_claude_links_are_rejected(self):
        for name in [".claude/skills/missing", ".claude/agents/missing.md"]:
            with self.subTest(name=name):
                self.link(name, "../../.agents/missing")
                self.check(1, "链接已断")
                (self.root / name).unlink()

    def test_claude_skill_link_requires_skill_body(self):
        self.write(".agents/agents/reviewer.md", "# Not a skill\n")
        self.link(".claude/skills/project", "../../.agents/agents")
        self.check(1, "解析不到 SKILL.md")

    def test_project_skill_cannot_use_an_external_body_or_resource(self):
        with tempfile.TemporaryDirectory(prefix="fusion-external-skill-") as external:
            source = Path(external)
            (source / "SKILL.md").write_text("# External skill\n")
            self.link(".agents/skills/external", str(source))
            self.check(1, "正文不在项目")
            (self.root / ".agents/skills/external").unlink()
            self.write(".agents/skills/project/SKILL.md", "# Project\n")
            self.link(".agents/skills/project/reference.md", str(source / "SKILL.md"))
            self.check(1, "指向项目外部")
            (self.root / ".agents/skills/project/reference.md").unlink()
            (self.root / ".agents/skills/project/SKILL.md").unlink()
            self.link(".agents/skills/project/SKILL.md", str(source / "SKILL.md"))
            self.check(1, "正文不在项目")

    def test_project_internal_aliases_and_shared_resources_remain_valid(self):
        self.write(".agents/skills/project/SKILL.md", "# Project\n")
        self.write("scripts/shared.md", "# Project reference\n")
        self.link(".agents/skills/project/reference.md", "../../../scripts/shared.md")
        self.link(".agents/skills/alias", "project")
        self.check()

    def test_skills_lock_json_is_rejected(self):
        self.write("skills-lock.json", "{}\n")
        self.check(1, "禁止提交 skills-lock.json")

    def test_agents_md_broken_relative_links_are_rejected(self):
        self.write("docs/real.md", "# Real\n")
        self.write("AGENTS.md", "See [real](docs/real.md#sec) and [ext](https://example.com).\n")
        self.check()
        self.write("AGENTS.md", "See [missing](docs/missing.md).\n")
        self.check(1, "存在无效链接 docs/missing.md")
        self.write("AGENTS.md", "See [real](docs/real.md).\n")
        self.write("components/web/AGENTS.md", "See [broken](missing-module-doc.md).\n")
        self.check(1, "存在无效链接 missing-module-doc.md")


if __name__ == "__main__":
    unittest.main()
