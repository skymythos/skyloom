#!/bin/sh
# 输出 Skill 标记和环境变量 MARK_X，证明脚本随 Skill 下载，并在步骤的环境中运行。
echo "SKILL_MARK=skill-5d1 env=${MARK_X:-unset}"
