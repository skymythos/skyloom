# Fusion 平台非内置 AI Artifacts

本目录仅维护**非平台内置的可选分发资产**（供维护者按需打 ZIP 导入或作为研发 Flow/WorkNode 模板使用），按“共享脚本层 + 内容语言 → 资产类型”组织。与平台能力强绑定的内置 System Skills（`skymythos-codegraph`、`skymythos-kg-query`、`skymythos-platform-cli`、`skymythos-connector-authorization`、`skymythos-flow-planning`、`skymythos-resource-authoring`）已收口至 `libraries/harness/systemskills/builtin/`，通过 Go 原生 `//go:embed` 直接随二进制交付，不再在本目录重复维护。

Control Plane 启动时不会读取、导入或发布本目录下的任何文件。

```text
ai-artifacts/
├── scripts/
│   ├── build-zips.py      # 确定性构建中英文文档 Skill 分发 ZIP
│   └── test_build_zips.py
├── shared/                # 跨语言共享脚本、许可证与 Office OOXML Schema（不使用符号链接）
│   ├── office-runtime/
│   └── office-skills/
├── zh-CN/
│   ├── skills/            # 非内置文档处理 Skill（docx / pdf / pptx / xlsx）、catalog.json 与 zips/
│   ├── flows/             # 研发 Flow YAML 模板
│   └── worknodes/         # 研发 WorkNode YAML 模板
└── en/
    ├── skills/
    ├── flows/
    └── worknodes/
```

## 按语言选择资产

`zh-CN` 表示简体中文，`en` 表示英文。目录语言指资产面向用户的主要说明语言，不是编程语言、权限或运行期模型参数。每个语言的 `skills/catalog.json` 维护该语言非内置文档处理 Skill 的版本和 ZIP 清单。

| 语言 | Skill（文档处理） | Flow | WorkNode |
| --- | ---: | ---: | ---: |
| 简体中文 | 4 | 2 | 11 |
| 英文 | 4 | 2 | 11 |

Flow 与 WorkNode 均提供中英文对照资产。WorkNode 的执行 Prompt 保留英文原文。英文资产名称使用 `-en` 后缀，英文 Flow 只引用相应的英文 WorkNode；版本、执行配置、输出合同与 Schema digest 保持一致。

## 显式导入与发布

- `<语言>/flows/*.yaml`：在目标 Workspace 的 Flow 页面导入为 Draft。
- `<语言>/worknodes/*.yaml`：在目标 Workspace 的 WorkNode 页面导入为 Draft。
- `<语言>/skills/zips/<name>.zip`：通过现有 Skill ZIP 导入入口创建 Draft。源目录供维护使用，管理员无需手工压缩。

导入、发布和使用仍以各资产现有权限为准。Flow/WorkNode 由获授权的 Workspace Admin 或 System Admin 管理；Skill 按目标范围校验管理权限。Draft 可暂时存在缺失依赖；发布与执行前必须通过当前权限、精确版本和 digest 校验。运行时读取已发布的 Registry/Marketplace Release，不直接执行本目录。

## 构建 Skill 分发包

从仓库根目录执行：

```bash
# 构建所有语言
python3 ai-artifacts/scripts/build-zips.py
# 只构建中文 Skill
python3 ai-artifacts/scripts/build-zips.py --language zh-CN
# 验证全部 ZIP 与维护源码字节级一致
python3 ai-artifacts/scripts/build-zips.py --check
# 输出到另一分发根目录，仍保留“语言/skills/zips”结构
python3 ai-artifacts/scripts/build-zips.py --output-dir /path/to/distribution
```

ZIP 默认位于 `ai-artifacts/<语言>/skills/zips/`，生成目录整体被 Git 忽略；源码和清单是版本化权威。ZIP 根目录直接包含 `SKILL.md`，不嵌套语言或 Skill 名目录，`scripts/` 保留可执行位。构建拒绝隐藏内容、符号链接、平台元数据、名称与版本漂移以及超限文件。`--check` 不修改分发包。

仓库合同测试现场构建两种语言的所有 ZIP，再通过真实 Skill `UploadZIP` 与 `Publish` 服务验证；Flow/WorkNode 使用现有解析与引用测试验证。测试中的发布不等于真实环境已发布。
