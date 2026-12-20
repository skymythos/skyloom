# TDesign 迁移 P0 清单（migration-manifest.json）

对应方案第 9 节「P0 生成 manifest」：只读盘点结果，不代表任何迁移已完成。`evidence` 故意留空，供实施时填浏览器/测试证据；`legacyRemoved` 全为 `false`。

## 字段含义

顶层：`generatedAt` 生成时间（ISO）；`baselineCommit` 生成时 `git rev-parse HEAD`；`branch`/`worktree` 盘点位置；`sourceDocuments` 规格来源；`summary` 计数；`notes` 复核发现。

- **routes**（91 条）：`path` 完整路径（含 `:param`）；`element` JSX 元素（含 props）；`pageComponent` 页面组件名；`pageFile` 组件实现文件；`family` 页面族（list/detail/settings/chat/workbench/auth/observability/admin/layout-redirect）；`lazy` 是否 `React.lazy`；`redirect` 是否重定向/legacy；`pageFrame` 实际是否渲染 `<PageFrame>`；`pageFrameInContract` 是否列入 `page-contract.test.ts` 的 `PAGE_FRAME_ADOPTERS`；`index` 为 index 路由；`notes` 个别路由说明。布局/守卫/嵌套路由组也计入，条数不等于业务页面数。
- **sharedControls**（39 条）：`implementation` ∈ radix/cmdk/sonner/owned/mixed，依据该文件直接 import 判定；`implementationEvidence` 为 import 来源；`exportedEntries` 公共入口名；`callSiteFiles` 为 `src/` 下（排除 `src/components/ui/` 自身与 `*.test.*`）import 该模块的文件数；`family`/`contract` 承接方案 5.2 节表格；`batch` 迁移批次。
- **chatEntries**（5 条）：`threadCallSite` 行号；`scopeExpression` 实际 scope 构造；`scopeNotes`；`independentDraft`/`draftOwner` 草稿归属；`capabilityBoundary` 权限与能力边界；`assistantUiPrimitives` 使用的 assistant-ui 原语。
- **actions**（17 条）：`command` 后端命令/operation 或前端本地；`callSites` 代码位置；`authority` backend/frontend/mixed 及`authorityNotes`；`needsConfirmation` 与 `confirmationReason` 表示代码证据不足、需实施确认。
- **batches**（P0–P6）：`scope`/`entryOrder`/`exitCriteria`/`source`/`dependsOn`，引用方案第 10 节。

## 生成方法（实际执行过的命令，均在 `components/console/web` 下）

1. 基线：`git rev-parse HEAD` → `236c1e026ac11fa5ecb1213fb32352d4d5098b46`。
2. 路由：`grep -nE '^\s*<Route' src/app.tsx src/pages/fusion-agents/routes.tsx`，用一次性 node 脚本解析 `<Route>` 嵌套栈得到完整 path，并把 element 映射回 `import`/`lazy` 声明文件；`lazy` 取 `React.lazy` 声明。
3. PageFrame：`grep -rln '<PageFrame' src/pages` 对照 `src/components/product/page-contract.test.ts` 的 `PAGE_FRAME_ADOPTERS`，分别记录实际使用与合同收录。
4. 共享控件：`ls src/components/ui | grep -v '\.test\.'`；实现来源 `grep -hoE 'from "[^"]+"' src/components/ui/<file>`；导出名用 node 正则提取 `export (function|const|class)` 与 `export {…}`。
5. 调用点：对每个 ui 模块执行
   `for f in $(ls src/components/ui | grep -v '\.test\.'); do grep -rlE "from ['\"][^'\"]*(components/ui|/ui)/${f%.*}['\"]" src --include='*.ts' --include='*.tsx' | grep -v '^src/components/ui/' | grep -v '\.test\.' | wc -l; done`
6. 聊天入口：`grep -rn 'AssistantThread' src --include='*.tsx' | grep -v '\.test\.' | grep -v 'components/assistant-ui/'`（得到 5 个生产调用点）；scope/草稿/门禁逐文件阅读对应行。
7. 动作归属：`grep -nE 'requestHTTP' src/lib/http-api.ts src/lib/groupchat-api.ts` 与 `grep -rn 'useMutation|mutationFn' src/pages src/components` 对照 `expectedRevision`/`idempotencyKey` 参数，只在有代码证据时标 backend。

## 校验

```bash
node -e "JSON.parse(require('fs').readFileSync('fixtures/tdesign-migration/migration-manifest.json','utf8'))"
node -e "const m=require('./fixtures/tdesign-migration/migration-manifest.json');console.log(m.routes.length,m.sharedControls.length,m.chatEntries.length,m.actions.length)"
```

## 边界

未运行 `pnpm build`/`pnpm check`（Lead 并行执行）；只改本目录两个新文件，`src/`、`package.json`、`pnpm-lock.yaml`、`context-kg/` 只读。统计数字来自真实命令，但「条目数」不是完成率；`callSiteFiles` 是引用文件数而非控件实例数。

## 2026-10-29 正式工具接线回归

在web目录执行（先完成production build）：

```bash
node fixtures/tdesign-migration/build-g1-tool-probe.mjs
node fixtures/tdesign-migration/g1-tool-browser.mjs --out /tmp/tds-g1
node fixtures/tdesign-migration/build-g2-tool-probe.mjs
node fixtures/tdesign-migration/g2-tool-browser.mjs --out /tmp/tds-g2
```

Playwright路径通过`PLAYWRIGHT_CORE_DIR`指定，Chrome通过`FUSION_CHROME`指定。探针剔除自身未分层CSS并注入当前production样式。G1使用真实AgentToolActivity，覆盖三档桌面及320px窄栏的展开、输入/长输出复制、分页和唯一登记卡。G2使用真实RunToolCallRow与API边界fixture，覆盖三档下完整JSON回放、重挂载、未知目录、截断和无权限零读取。结果只支持客户端接线与布局，不证明真实认证/数据库/模型生产结果。

## 非 Task 生成式 UI 回放

在 web 目录，先用当前源码完成生产构建；`MODEL_UI_FILE` 指向真实模型候选 JSON，`PLAYWRIGHT_MODULE` 指向本机 playwright-core，`FUSION_CHROME` 可指定 Chrome。下面分别运行原始候选和派生的 synthetic-long（Summary 文本扩展到 6000 字节并附尾标记）：

```bash
export MODEL_UI_FILE=../../../output/verification/tdesign-real-model/generated-ui-current.json
export PLAYWRIGHT_MODULE=/path/to/playwright-core
node fixtures/tdesign-migration/non-task-browser.mjs
CASE=long node fixtures/tdesign-migration/non-task-browser.mjs
pnpm exec vite preview --host 127.0.0.1 --port 4328 --strictPort &
for case_name in original long; do
  for thread in 0 1; do
    for width in 1024 1440 1920; do
      CASE=$case_name THREAD_INPUT=$thread VIEWPORT_WIDTH=$width node fixtures/tdesign-migration/non-task-routes-browser.mjs
    done
  done
done
```

结果分别写入 `output/verification/tdesign-non-task/browser[-long]` 和 `routes[-long]`。长候选为合成派生，报告分别记录来源和候选 SHA；长载体回放检查尾标记、独立截断预览、重复事件单卡以及重新加载。ACP 探针是共享组件；Workspace 和 Thread 路由、GroupChat、Session、Sidecar 使用隔离 fixture，不证明真实认证、后端持久化或业务端到端。
