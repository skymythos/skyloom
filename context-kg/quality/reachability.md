---
type: Quality Standard
title: 前后端与 API 可达性检测
description: 规定 Knip、Go deadcode 和 API 对账的入口、证据边界、存量基线与新增问题门禁。
tags: [quality, reachability, knip, deadcode, api, 可达性, 死代码]
status: stable
updated: 2026-12-07
sources:
  - id: scanner
    resource: ../../scripts/quality/reachability.py
    title: 报告和基线检查共同入口
  - id: frontend
    resource: ../../knip.json
    title: 前端入口与分析范围
  - id: ci
    resource: ../../.github/workflows/reachability.yml
    title: PR、主分支和夜间可达性检查
---

# 前后端与 API 可达性检测

## 执行

在仓库根目录执行；检查阶段不安装工具、不自动删除源码、不更新基线。

```bash
pnpm install --frozen-lockfile
GOWORK=off go install "golang.org/x/tools/cmd/deadcode@$(cat tools/deadcode.version)"
make reachability-report
make check-reachability
```

依赖锁定 Knip 6.43.0、解析器 @babel/parser 7.29.9 和仓库已有的 YAML 库 2.8.2；deadcode 版本来自 `tools/deadcode.version`，执行时核对实际二进制版本。报告输出到本地忽略的 `output/quality/reachability/`：

- `report.md`：完整候选清单与全部 API 对账表。
- `report.json`：状态、范围、逐项证据、扫描错误和新增问题。
- `knip-{all,production}.json`：前端原始报告。
- `deadcode-linux-{amd64,arm64}-{production,tests}.json`：后端四种组合的原始报告。
- `api.json`：每个接口的前端引用、直接注册与路由表声明。
- `*.log`：解析与执行失败诊断。

`report` 在完整扫描后允许存量问题；`check` 对比版本化基线，只阻断新增的确定问题。退出码 `0` 为本次命令成功，`1` 为新增确定问题，`2` 为工具缺失、版本不符、超时、配置/解析失败、缺失基线等未完成状态。即使一个扫描失败，仍收集其他扫描的报告，但总状态失败。扫描前后对源码、锁文件、工具和环境做指纹比较；输入变化会使本次结果失效。

## 检测范围与判定

| 范围 | 入口与证据 | 新增问题阻断条件 |
| --- | --- | --- |
| Console | Knip 生产模式从 main.tsx 及插件生产入口开始；默认模式另含测试、预览和工具入口 | `src/` 的文件或未解析导入在两种模式中均未使用/未解析 |
| Go | go.work 中全部自有模块共同分析，保留所有服务、CLI、辅助程序入口；SDK 依赖参与加载，第三方结果不进入清理清单 | 自有 internal 函数在 Linux amd64、arm64 的生产与测试四次分析中均不可达 |
| API | OpenAPI bundle、前端 operation-map、后端 operation ID 表与手写 Console 调用对账 | 未知操作别名、别名目标或被调用的生成客户端不在合同中、后端 ID 缺失/漂移/多余 |

Go 采用实际镜像的 `CGO_ENABLED=0`、无额外 build tags；结果不能推及 macOS、Windows、CGO 或其他 tags。共享 `libraries`、`contracts` 的公开 API 即使没有本仓调用也只列为候选，不能由扫描证明外部消费者不存在。生成代码和第三方代码不作为清理对象。

前端报告另列未用导出、依赖，以及仅测试/预览使用的实现。这些项保留审查价值，暂不作为确定问题阻断；不能把预览入口全部加入生产入口而掩盖其产品使用状态。根目录脚本的引用也纳入完整报告，但不按 Console 封闭应用的规则自动阻断。

API 对账使用 AST 读取调用，识别改名导入、namespace 调用、生成客户端、字面别名和直接 fetch/EventSource/WebSocket。前端引用排除 Knip 已识别的无入口文件与未使用导出，内部函数保守计入。动态表达式单独列为待核实项。

直接 ServeMux 注册、共享注册 helper 与 Handler 路由表声明分别留证；静态声明不能证明组装函数实际执行、运行配置启用或鉴权成功。缺少 Console 消费者、仅有间接注册证据、无法解析的 URL，以及非 Console 消费者均须核查，不能自动删除接口或阻断新增接口设计。

## 基线与门禁

首次完整报告生成后，使用 `python3 scripts/quality/reachability.py baseline` 冻结存量确定问题到 `scripts/quality/reachability-baseline.json`；已有基线时命令拒绝再次初始化。最初记录的 37 项 Go internal 候选及 4 项 API ID 差异，已于 2026-10-30 逐项核对并清理；原基线检查确认 41 项全部 resolved 后，仅移除这 41 个条目，当前基线为空。没有重置扫描范围或接受新增问题。

4 项 API 差异在初始 HEAD 已存在：`PUT /api/v1/role-im/group-consent`、`PUT /api/v1/role-memory/entries`、`DELETE /api/v1/role-memory/entries` 和 `PUT /api/v1/role-memory/settings`。旧 ID 生成器只枚举 GET/POST；现已覆盖全部八种 OpenAPI HTTP 方法，并重新生成 564 项映射。接口行为、路径和存量数据保持不变；生成器回归与中间件回归防止再次遗漏 PUT/DELETE。

标识使用文件、包和符号，不使用易随编辑漂移的行号；删除调用方暴露未修改的被调函数时，也能识别为新增问题。已有问题消失时列入 `resolvedIssues`。基线只能经审查维护，不得为使检查通过而重置、扩大条目或改写扫描范围。

本地 pre-push 入口通过 `check_cache.py --if-changed "$base"` 在无可达性相关变更时跳过，相关变更时运行 `reachability.py check --go-targets linux/amd64` 执行单平台快速检查（生产与测试两次分析）；完整双架构扫描（`linux/amd64` + `linux/arm64`）继续由 `make check-reachability`、`make reachability-report` 与远端 CI 入口提供，两者子缓存按目标平台隔离。本地 commit 不运行检查。2026-11-02 按发布要求暂停 PR、main push 和夜间自动测试触发，本地推送门禁保持启用。推送检查复用仓库已有内容缓存，源码、锁文件、规则、环境和实际 deadcode 二进制变化会使缓存失效。

CI 无论检查成功或失败均保存完整报告；上传不能覆盖检查失败。GitHub Actions 当前不可运行，配置落地与本地通过不等于远端 required checks 已启用；合入前遵循本地 `pre-push` 与 `make verify-heavy` 验收要求。

## 回归验证

`make check-quality-gates` 覆盖失败传播、缺报告/无效 JSON、基线比较、跨平台和测试入口合并、动态引用、生成客户端、Go 注册 helper、接口合同漂移及缓存工具变化。

门禁接入还需真实违规验证：临时增加无入口前端文件、不可达 Go internal 函数并将真实调用改为未知 API 别名，同一 `check` 返回 `1` 且报告三项新增问题；恢复后原命令返回 `0`。临时样例不能留在产品代码或基线中。
