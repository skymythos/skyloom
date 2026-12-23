#!/usr/bin/env bash
# 检查代理 Skill、子代理与 AGENTS.md 入口的布局完整性：
# 1. 正文只在 .agents/，.claude/ 只放能解析的符号链接；
# 2. 禁止提交 skills-lock.json（不允许外部三方 Skill 漂移）；
# 3. 根目录及 components/*/AGENTS.md 中的相对 Markdown 链接必须指向仓库内存在的文件。
set -euo pipefail
shopt -s nullglob
cd "$(git rev-parse --show-toplevel)"

fail=0
report() { echo "check-agent-skills: $*" >&2; fail=1; }

if [[ -e "skills-lock.json" ]]; then
  report "禁止提交 skills-lock.json，项目 Skill 只维护在仓库 .agents/skills/ 内"
fi

for entry in .agents/skills/*; do
  [[ -f "$entry/SKILL.md" ]] || report "$entry 缺少 SKILL.md 或链接已断"
done

if ! python3 - <<'PY'
from pathlib import Path
import re
import sys

root = Path.cwd().resolve()
failed = False

skills_dir = root / ".agents/skills"
if skills_dir.is_dir():
    for entry in skills_dir.glob("*"):
        body = entry / "SKILL.md"
        if body.is_file() and not body.resolve().is_relative_to(skills_dir):
            print(f"check-agent-skills: {entry.name} 的正文不在项目 .agents/skills 内", file=sys.stderr)
            failed = True
        for path in [entry, *entry.rglob("*")]:
            if path.is_symlink() and not path.resolve().is_relative_to(root):
                print(f"check-agent-skills: {path.relative_to(root)} 指向项目外部", file=sys.stderr)
                failed = True

# 校验根目录与模块 AGENTS.md 中的相对 Markdown 链接均指向存在文件，防止文档入口腐烂。
agents_files = []
root_agents = root / "AGENTS.md"
if root_agents.is_file():
    agents_files.append(root_agents)
components_dir = root / "components"
if components_dir.is_dir():
    for candidate in sorted(components_dir.glob("**/AGENTS.md")):
        if "node_modules" in candidate.parts or "third_party" in candidate.parts:
            continue
        agents_files.append(candidate)

link_re = re.compile(r'\[[^\]]+\]\(([^)]+)\)')
for agents_md in agents_files:
    text = agents_md.read_text(encoding="utf-8")
    rel_src = agents_md.relative_to(root)
    for raw_target in link_re.findall(text):
        target = raw_target.strip().split("#", 1)[0]
        if not target or re.match(r'^(?:https?:|mailto:)', target):
            continue
        resolved = (agents_md.parent / target).resolve()
        if not resolved.exists() or not resolved.is_relative_to(root):
            print(f"check-agent-skills: {rel_src} 存在无效链接 {raw_target}", file=sys.stderr)
            failed = True

raise SystemExit(1 if failed else 0)
PY
then
  fail=1
fi

for entry in .claude/skills/* .claude/agents/*; do
  [[ -e "$entry" || -L "$entry" ]] || continue
  if [[ ! -L "$entry" ]]; then
    report "$entry 是真实文件或目录，正文应放在 .agents/，这里只放符号链接"
    continue
  fi
  case "$(readlink "$entry")" in
    ../../.agents/*) ;;
    *) report "$entry 没有指向 .agents/" ;;
  esac
  if [[ ! -e "$entry" ]]; then
    report "$entry 链接已断"
  elif [[ "$entry" == .claude/skills/* && ! -f "$entry/SKILL.md" ]]; then
    report "$entry 解析不到 SKILL.md"
  fi
done

exit "$fail"
