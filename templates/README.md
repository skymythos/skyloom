# Community Templates

本目录预留用于存放社区可选导入的 Flow、WorkNode 与 Skill 模板资产。

- Control Plane 启动时不会自动读取、导入或发布本目录下的任何文件。
- 与平台能力强绑定的内置核心 System Skills 已通过 Go `//go:embed` 收口至 [`libraries/harness/systemskills/builtin/`](../libraries/harness/systemskills/builtin/)，随二进制直接交付。
- 如需维护可分发 Skill 包，构建产生的 `zips/` 目录已被 `.gitignore` 忽略。
