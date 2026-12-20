---
name: skymythos-codegraph
version: 1.5.0
description: 使用本地 CodeGraph 建立或同步代码索引，定位实现、追踪调用链并评估变更影响。
---

# SkyMythos CodeGraph

本 Skill 只调用 Sandbox 内的 `codegraph` CLI，不依赖 CodeGraph MCP。

## 核心流程

1. 确定目标项目目录。优先使用用户指定路径；否则使用当前工作目录所在的 Git 根目录。
2. 运行索引准备脚本：`python3 scripts/ensure_index.py <project-path>`。以脚本成功输出 JSON 且最终索引状态为 `complete` 作为完成条件。
3. 根据问题读取 `references/query-playbook.md` 选择命令组合。
4. 首轮使用 `codegraph explore` 获取相关符号源码和调用路径；随后只用解决问题所需的 `node`、`callers`、`callees`、`impact`、`affected` 或 `files` 收敛证据。
5. CodeGraph 无法覆盖目标语言、生成代码或索引失败时，再使用 `rg`、读取文件或语言工具补足，并标明回退范围。

## 查询原则

- 查询同时包含“目标 + 场景 + 已知锚点”。
- 架构问题先看有限深度文件树，再分别探索入口、核心服务和持久化边界。
- 影响问题同时检查直接调用方、跨层依赖和受影响测试，不把图遍历结果表述为绝对完整。
- 保持查询窄而可证实，只有当前结果不能回答问题时才扩大范围。

## 输出合同

输出索引状态、场景、入口符号与文件行、关键链路、结论、影响/风险和未确认项。每个关键判断至少关联一个文件、符号或调用路径证据。

## 故障处理

- 找不到 `codegraph`：明确报告 Sandbox 工具链缺失，可回退到仓库原生工具继续任务。
- 遇到锁错误：确认没有活跃索引进程后运行 `codegraph unlock <project-path>`，然后重试一次。
- `sync` 失败：保留错误输出；确认不是锁冲突后运行 `codegraph index <project-path>` 完整重建一次。
- 目标目录是用户主目录或文件系统根目录：拒绝建立索引，改为传入具体项目目录。
