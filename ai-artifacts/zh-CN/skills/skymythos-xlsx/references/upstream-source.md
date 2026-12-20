# 上游来源

- 仓库：https://github.com/anthropics/skills
- 提交：`c82f95bc9d46711013adb11f692bcd915f559ce0`
- 路径：`skills/xlsx`
- 许可证：Apache-2.0（完整条款见根目录 `LICENSE.txt`）

Fusion 发行版保留原始 Apache-2.0 许可证与上游脚本，仅适配平台资产命名（`skymythos-xlsx`）与中文说明文档；同时在 `scripts/recalc.py` 中补充了面向 `libreoffice-nogui` 环境的 `OOXMLRecalcMode=0` `--convert-to xlsx` 兜底重算逻辑，以规避无 GUI 工具包下 Basic 宏退出中止问题；所需命令行及 Python/Node 依赖已预装在 Fusion 运行时镜像（`deploy/images/Dockerfile.toolchain`）中。
