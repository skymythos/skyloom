# 任务归集与验证 workflow

统一入口：唯一的主 worktree 使用 `codex/integration-product-tasks`。原功能分支和旧 worktree 已清理，历史保存在本地备份中；编排实验只保留独立分支与备份。

本次费用功能只验证大概费用的估算：使用基础单价与明确的长上下文阶梯，无法确定的价格保持未知。不构建并安装新版本到 OrbStack 或阿里云，不发起付费模型调用来核对供应商账单，不比较实际扣费。下表的真实环境操作作为另行安排的功能验证，不是费用估算的完成条件。

## 执行顺序

| 阶段 | 任务 | 验证与完成条件 |
| --- | --- | --- |
| 1. 统一代码 | 同步 main，归集 #41–#49和 agent-runner 修复 | 基于最新 main，按功能归集来源代码；无未解决冲突与实验依赖 |
| 2. 统一价格 | 基础价 + 明确阶梯；忽略分时折扣；价格冲突、多 TTL 和未知条件不猜价格 | 真实目录 fixture、持久化估算、阈值边界、重复 ID 和来源冲突测试通过 |
| 3. 快速回归 | 质量脚本、预算准入、沙箱停止竞态、Python 测试修复 | `quick` 通过；`coverage` 中价格导入与预算检查改动行覆盖率 ≥80% |
| 4. 全量回归 | Console、Go 模块、Postgres、构建 | `regression` 所有步骤通过；记录跳过项目，不能用普通单元测试代替真实环境验证 |
| 5. 本地功能 | 价格估算与预算准入；Console 桌面交互 | 使用 fixture 和测试核对估算、阈值与未知价格；桌面验收有证据；真实环境功能另行安排 |
| 6. 收口 | 对照结果修正原 PR、运行远程 CI | CI 成功；记录尚未进行的真实环境验证；部署和供应商账单核对不属于本任务 |

## 本地可执行步骤

依次运行，前一步失败先修复。每次执行产生独立目录，记录提交、基点、工作区差异哈希和每步日志。代码变化后不能复用旧结果。

```bash
python3 scripts/quality/integration-workflow.py quick
python3 scripts/quality/integration-workflow.py coverage
python3 scripts/quality/integration-workflow.py regression
```

结果默认保存在 `/tmp/fusion-workflow/`。可以用 `--output /绝对路径/新目录` 指定长期保存位置。脚本失败时返回非零退出码，后续阶段不自动执行。

`coverage` 使用 `go test -race`、固定版本 `gocover-cobertura` 和 `diff-cover`。按 `tools/diff-cover.version` 安装 diff-cover；可用 `DIFF_COVER_BIN` 指定可执行文件。它只检查价格导入和预算检查两个文件；其余改动行的完整覆盖率仍由 CI 验证。#42/#47 已报告的旧失败是覆盖率报告路径错误，不是已测出的覆盖率不足；归集分支包含路径修复。


可选的 `e2e` 入口保留供另行安排的真实环境功能验证，本任务不执行。它需要准备当前提交的本地环境与 credentials.env，默认读取 `~/Downloads/apigo-key`。密钥不得写进日志或提交。该阶段调用真实模型，有调用费用；只运行 smoke、manual、budget、daily-brief，不用于供应商账单核对。真实 Rust 安装、不限预算的产品操作和实际结果投递另外记录；不能由这些场景的成功推断完成。

## 功能验收表

| 功能 | 操作 | 需要保存的证据 |
| --- | --- | --- |
| 价格 | 导入基础与阶梯目录，保存后重新读取；阈值前后计算；未知价格设置有限预算 | 目录样本、输入/输出/缓存用量与估算结果；拒绝原因 |
| 预算 | 新建默认为 0；保存时保留不限预算；有限预算缺价格拒绝 | 默认值、序列化结果、准入测试；实际运行另行验证 |
| 沙箱 | Run 节点执行 rustc；在 prompt 写出前停止；并发连接关闭 | 沙箱日志、停止结果、竞态/压力测试日志 |
| daily-brief | 运行场景并核对产物与引用；单独验证实际结果投递 | runId、产物、引用、投递记录 |
| Console | production build 下验收 1024/1440/1920px；需要超宽时追加 2300px | 截图、溢出检查、computed style、键盘/焦点记录；缺视口即未验证 |
| 上下文与工作区 | 校验 Claude/Pi total 修正后仍有明细；实际打开 VS Code 工作区 | 真实用量事件、展示结果、工作区 URI 与打开结果 |

不重置现有数据库、不启动 spike-postgres 抢占 55432、不批量停止容器。普通回归使用 Makefile 的临时数据库容器。

## 独立实验

Temporal 与 Postgres 编排对比只保留在独立实验分支 `spike/run-orchestration`，不进入产品代码、go.work、产品提交历史或本 workflow。实验结果只作技术评估证据。
