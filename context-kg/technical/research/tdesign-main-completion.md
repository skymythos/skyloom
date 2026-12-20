---
type: Implementation Review
title: TDesign main续作验收
description: 对照统一前端方案核对main实现，记录全部聊天入口回放、声明式生产工具、真实模型生成与分层验收。
tags: [tdesign, assistant-ui, generative-ui, acceptance]
status: draft
updated: 2026-10-29
sources:
  - id: plan
    resource: ../proposals/tdesign-console-migration.md
    title: 统一前端方案
  - id: activity
    resource: ../../../components/console/web/src/components/agent-tool-activity.tsx
    title: 正式共享工具展示
  - id: task-details
    resource: ../../../components/console/web/src/pages/fusion-agents/run-tool-call.tsx
    title: Task授权正文与生成UI
  - id: persisted-json
    resource: ../../../components/console/web/src/components/assistant-ui/generative-ui/persisted-tool-artifact.tsx
    title: 完整持久JSON提取
---

# 当前范围

用户明确要求在本地 main 续作；起点 HEAD 为 c6d6da70d，已含基础视觉/主题/目录与探针，不计作本轮新实现。后续获得“仅本任务提交并部署本地 OrbStack，不推送远端”的明确授权。当前 main 已包含代码提交 9e1263cf2、9507a64eb、42197daf；本地运行镜像源为 42197daf1f5b9bea54c1bc998b4936ef29bea21e，Helm revision 61。原有并行 dirty/untracked 保留，未推送 Git 远端。下文首轮记录为历史阶段，最终发布和验收以文末为准。

# 盘点与实际补齐

- 基础视觉和主题已存在。固定版本TDesign缺失等价ARIA/focus trap，现行规范选择原生/Radix维持交互权威，不能把这些保留项等同迁移遗漏。
- 原生Part和工具卡目录原先仅在探针可用。正式共用AgentToolActivity已接入只读登记卡，保留原Disclosure、复制、加载完整输出children、调用ID、时长及未知/等待/取消状态；不注册执行handler。
- 生成UI修复同artifact ID跨scope/message的最后合法快照复用，避免新作用域无效候选展示旧内容。
- Task存在持久工具正文载体。授权展开后沿原useToolContent查询，完整未截断且执行completed的显式fusion.ui/1 JSON可渲染；schema、目录和组件树继续校验，宿主提供workspace/Run/Attempt/运行代次身份，不把Sequence当内容revision。

# 持久载体证据与边界

调用链为Agent Runner的ACP toolResultMessage → 工具正文记录/脱敏限长 → automation_tool_calls持久正文 → Control Plane ToolCallContent权限/正文授权/读取审计 → useToolContent → RunToolCallRow授权展开。此路径已有字符串正文，JSON可在其中携带spec/catalogVersion；不需要单独建artifact表才能回放。

正文truncated、未完成调用、普通JSON和Markdown代码块不被猜为生成UI。宿主身份不取模型自报字段，模型不获得可执行回调。API拒绝或失败时不得继续呈现旧缓存的生成卡。

Task Run 工具详情与聊天 SessionTimeline 分别验收；后续非 Task 接入使用独立完整载体，不从可能截断或格式化的 ACP 预览猜测 UI。真实模型生成与已登录业务持久化证据分别记录。

# 首轮验证记录（历史阶段）

生产网络fixture不证明真实认证/模型E2E。本轮检查：

- `pnpm --dir components/console/web check`：退出0；最终build包含再次TypeScript/i18n检查。
- `pnpm --dir components/console/web build`：退出0；保留既有大chunk提示，不调高阈值掩盖。
- `pnpm --dir components/console/web run test:i18n-check`：7项通过。
- 相关生成UI/校验/工具卡、真实RunToolCallRow组合测试通过；权限拒绝/403旧缓存、截断、运行代次、跨scope快照/渲染异常恢复均有回归。
- 独立production构建浮层矩阵24组视口×主题×密度及2组窄栏，控件画廊4组，全部零失败/页面异常。证据：`components/console/web/output/playwright/main-overlay-20261029/`。
- G1真实AgentToolActivity：1024/1440/1920×全宽/320px，共6组，实际复制输入/长输出、分页children和唯一登记卡均通过，无横溢出/页面异常。证据：`components/console/web/output/playwright/g1-tool-20261029/`。
- G2真实RunToolCallRow：三档×完整/未知目录/截断/无权限共12组，通过；关闭重开单卡、无权限零读取。证据：`components/console/web/output/playwright/g2-tool-20261029/`。
- 首轮全量测试与修复并行，1文件1项失败、512文件5008项通过；失败为错误恢复新用例，最终源码独立15项及联合25项重跑通过。最终冻结源码后全量重跑退出0：515文件、5016项通过；保留首轮失败记录，不把首轮称为全通过。
- 能力市场/工作区设置真实路由40组及Workspace Chat回归通过，零pageErrors/rejectedWrites/failures；前者报告不再硬编码已修复preflight缺口，检测到样式覆盖会非零失败。证据：`output/playwright/tdesign-page-slices/main-final-20261029/`、`output/playwright/workspace-chat/main-final-20261029/`。
- KG结构检查通过，保留既有无关断链警告；本轮diff空白检查通过。


# 2026-10-29 非 Task 续作

用户再次授权直接在 main 补齐非 Task 回放和验证。随后明确授权仅本任务提交并部署本地 OrbStack，不推送远端；发布使用独立干净 worktree 提取任务补丁，保护原 main 的并行改动。

## 完整载体和展示入口

| 入口 | 完整载体与宿主边界 | 实际实现 |
| --- | --- | --- |
| Workspace Chat | ACP completed 工具事件的 `data.uiArtifact`，与可截断摘要独立；宿主绑定 Workspace、Conversation、Turn、scope | Agent Runner 独立保存最大64KiB JSON；AgentACPTimeline 仅终态渲染，重连去重 |
| 独立 Thread | 同一已授权历史 Turn 的第一条 assistant 消息承载 ACP timeline | 复用完整事件与宿主作用域，不重复挂载权限按钮 |
| SessionTimeline | completed 事件独立字段，宿主含 Task、Session、Attempt | 与 Task 工具详情入口分别回归，不从截断摘要猜测 |
| GroupChat | 群消息对象正文的可选 `uiArtifacts`；宿主含群、主题、代次、受众与Owner | Root 只取当前 Turn；专业成员只取自身 Execution 当前 WorkNode Attempt，经原 target 授权读取 |
| 临时 Sidecar | Runtime 终态与 HTTP 返回的可选 `uiArtifacts` | 只读工具收集器和本地消息回放；宿主绑定 Conversation、消息和 nonce，现有合同不持久化历史 |
| 普通 assistant_chat 助手会话 | 持久化 `turn.succeeded.data.uiArtifacts` | 成功 Turn 的第一条正式 assistant 消息挂载；重复事件/多消息只一张，403 与切 scope 不复用 |

GroupChat/Sidecar 每消息最多8项，每项候选最大64KiB、toolCallId 最大128字节并去重。GroupChat 最终序列化正文与读取共用1MiB上限，超过明确失败，避免“写入成功但历史读不回”。旧消息字段可缺省，不需要 SQL 迁移。OpenAPI、Go API 与 Console SDK 通过正式生成流程同步。

## 生产声明式工具

新增 `fusion_ui_present__v1` 只读 RuntimeTool，接受显式 `fusion.ui/1` 与 `fusion.console/1`；当前生产工具开放 Stack、Row、Summary、Metric 四组件子集。限制组件、props、枚举、文本、节点数、深度及序列化后64KiB，拒绝自报 source/id/revision、回调和外部资源。Runtime 原有参数预算继续生效，不为展示工具提高全局预算。

工具挂到已有授权 Runtime 能力路径；原生 Sidecar 的无 MCP 边界保持，不能据此宣称所有 native backend 均可主动生产。前端仍作完整目录校验，宿主绑定身份；模型无法选择用户或 Workspace。

独立复核和真实调用修复 GroupChat 写读预算不一致、JSON `<>&` 转义膨胀及多层桥接丢失 SourceCallID。最终由 `CallToolParamsWithSourceID` 共用构造 MCP `_meta`，贯穿 Responses、platformmcp Session、remote callback 和 AgentBotServer 第二层 MCP。元数据键为 `fusion.io/sourceCallId`，最大512字节；模型参数不能冒充，旧 header fallback 保留。新增 Client → gRPC AgentBotServer → Eino → 模拟 Responses → 双层 MCP → collector 集成回归，断言精确 provider ID、Turn、Workspace 与非空 UIArtifact。

## 真实模型生成证据

使用本地安装点已配置、加密保存的模型，在 Pod 内解析配置与密钥；未将凭据导出到工作区。只执行合成算术任务和只读展示工具，不读取业务对话或写业务数据。

最终严格验证使用当前源码 Eino Runtime（临时 test binary，未替换服务或部署镜像），断言恰好1项结果、实际 SourceCallID 非空、版本/目录正确、Summary 有文本、Metric 数值为79。真实供应商执行结果：2次模型调用、1次工具调用，inputTokens=1461、outputTokens=351，7.15秒通过。产物 `output/verification/tdesign-real-model/generated-ui-current.json`，SHA256=`16c6123a3fb46ff6cc809e8dc201c3c2f21b0ad6b30df5e400f51d1df33105b1`。

同份 JSON 经正式 GenerativeUiArtifact 校验及 production 主 CSS，在1024/1440/1920三档实际浏览器渲染通过，无 fallback、页面错误或横溢出。证据 `output/verification/tdesign-real-model/browser/`。这证明真实模型能调用生产工具并生成可渲染协议，不等价于登录用户业务会话的端到端持久化。

此前较弱断言与 revision 60 的真实调用均未证明完整收集：工具虽 completed，持久事件仍无 UIArtifact。定位到 remote/server 重建 MCP 参数再次丢失 SourceCallID；42197daf 修复并补集成回归，revision 61 的真实生成、持久化与历史回放通过。保留失败阶段记录，不把工具完成等同卡片已入库。

## 路由与验收层次

路由清单91条均关联组件或路由契约证据；新增真实 App/OnboardingGate 路由合同，与既有路由测试联合32条通过。页面测试首轮1845条中1条 TaskDetailPage 超时，定点重跑通过；最终全量结果另记，不覆盖原失败记录。

全新匿名浏览器访问真实 `https://fusion.localhost` 全部91条路由：82条受保护路由的登录保护及完整 next 路径通过；6项公开页包括错误反馈/返回动作通过；3项仅观察。零 pageerror、零写请求。证据 `output/verification/tdesign-all-routes/public-browser/report.json`。该匿名矩阵运行于升级前部署；它证明当时的路由保护，不冒充 revision 61 的逐业务验收。

首次本机配置账号通过正式 `/auth/login` 返回401；用户随后在右侧完成登录。已通过真实登录态验证流程草稿自动保存和刷新、发布前置条件、普通 assistant_chat 助手实际模型79及手动选择历史恢复、个人资料取消草稿、知识空检索、开发机终端pwd、配置/目录导航。MCP Connector工具目录加载失败，但市场实时发现成功，不能推断整个MCP服务故障。`route-matrix` 中 businessAcceptance 保持 unverified，组件测试和匿名保护均不替代登录业务验收。最小步骤见 `components/console/web/fixtures/tdesign-migration/route-acceptance-gaps.md`。

## 本轮集中回归

- 最终 Console production build、类型/i18n检查通过；i18n脚本7项通过，保留既有大chunk提示。
- 干净发布版本全量 Vitest：508个文件、4967项通过。主目录曾有518文件5044项通过，但其中包含其他任务改动，仅作历史工作区证据。保留先前页面单次超时及其定点成功记录。
- chat、workspace、groupchat、bootstrap/application、remote、platformmcp、eino、agentsession、ACP driver、managed execution、managedrole 共11个相关 Go 包完整 race 测试通过；新增/修改测试后对应包定向 race 再通过。控制面与Agent Runner完整构建通过。
- 增量 lint 首轮发现新校验函数复杂度、MCP方法复杂度和测试errcheck问题，已拆分并复检；最终相关包 `0 issues`。展示工具覆盖100%，校验函数93.8%–100%。最终干净发布源码相对 c6d6da70d 的 Go 增量覆盖：387可执行改动行、314覆盖，81.14%，80%门槛通过；合并未变文件完整 profile 与最终 remote/platformmcp 重跑 profile，不把整个 dirty checkout 计作本任务。
- 非Task隔离浏览器：共享ACP、真实SessionTimeline/GroupChatPage/SidecarChat各三档；Workspace/Thread生产父路由各三档、两次加载、重复事件唯一卡通过。原模型JSON为307字节；另从其派生6277字节 synthetic-long 候选，截断预览不含尾标记而完整卡片含尾标记，两类报告分别保存SHA。证据 `output/verification/tdesign-non-task/{browser,browser-long,routes,routes-long}/`。夹具不证明真实后端持久化与授权。
- ACP提取与原生工具事件补回归：大于4096字节完整结果、正文尾标记、稀疏状态更新、结构化/字符串结果及非协议/超限拒绝。Group终态载体补当前Turn隔离、8项上限、ACP去重与边界。
- KG结构检查通过，保留既有无关断链警告；本轮diff空白检查通过。知识索引/技术日志同步，QMD全文索引未执行。

## 当前未完成项

- 91路由完整业务成功/失败/非管理员矩阵未完成：当前无可访问 IM 群、知识文档/索引与非管理员测试身份，真实群成员贡献、知识命中及权限切换尚缺资源。Workspace/Thread/GroupChat 各自真实业务完整回放仍不能由共享 fixture 或助手成功链路替代。
- MCP Connector 管理页“加载工具”失败仍待定位；同一 MCP 的市场实时发现成功。此项来自升级前业务巡检，本轮未修改该目录服务，尚未证明升级后已修复。
- 官方 present 前端结果续跑和动态写表单属于后续扩展，不在本轮只读回放范围。
- 原有 Radix 行为层是具名保留项；不以删依赖代替行为验收。

## 发布前追加复核

发现普通 assistant_chat 主会话未消费成功事件的 uiArtifacts，已补宿主投影：当前成功Turn的第一条assistant消息渲染，重复事件/多消息只挂一次，失败/运行/取消不显示，403和切scope不复用旧卡。保留原SSE快照游标合并，不将空事件快照猜为撤权；真实父页面两项新增回归通过。发布分支只包含本任务，身份作用域、Lark与其他并行改动均排除。

发布前独立复核追加修复：生产工具把组件key从可选改为必填并对齐前端稳定格式、同级唯一及NUL文本限制，避免“工具成功但回放fallback”；临时Sidecar遇401/403/404撤下旧卡并保留失败草稿，普通网络错误不猜撤权；群Root最终回执仅成功Turn附卡。对应生产工具/真Sidecar/群终态回归与lint通过。三个代码提交均正常 pre-commit 通过；9e1263cf2、9507a64eb、42197daf 对应完整 pre-push 均退出0。42197daf 重跑 gate-tests 与 Go 门禁，前端输入未变，门禁按正式缓存复用已通过结果；没有绕过检查。


## 本地部署与保护证据

- 本地 `orbstack` / namespace `fusion` / release `fusion`，最终 revision 61，`healthz`、`readyz` 均200。仅使用 `localhost:5001` 镜像仓库；未推送远端 Git 或远端镜像。
- Control Plane digest：`sha256:96158ed2b7d99802588a02c49e2592efac9cd38b546d11f81956a362a41443d7`；runtime digest：`sha256:afce5d4ba9b47e6a7bb4c65d8b41f29c520d4ae4d7de760b6d995dd94c9a830d`。两者 source label 均为42197daf完整提交，image smoke 通过；服务静态资源 SHA256 与构建产物核对一致。
- revision 58 首次启动因旧安装 Chart 自动注入当前 CLI 已删除的 `sandbox-writer-seccomp-profile` 参数失败，立即回滚为 revision 59、恢复健康。核对当前 Chart 显式移除要求和完整 CLI 参数，仅删除此旧参数，revision 60 成功；修复双层 MCP 后 revision 61 成功。不隐去失败和回滚过程。
- 部署前保存实际安装 Chart、values、资源/配置快照和 PostgreSQL `pg_dump -Fc`，`pg_restore --list` 成功；不宣称已备份全部业务卷。最终逐项核对18个非目标资源/PVC和20个原有 Secret/ConfigMap 未变，既有用户 Sandbox UID 保持，未重启或升级其运行容器。备份包含敏感值，保存在权限受限本机目录，不纳入仓库。
- 发布干净 worktree 只提取本任务变更；main 快进只更新引用和 index，前后分别保护345/370项工作文件字节与模式。未混入 Lark、运行身份 Scope、Sandbox/记忆、原型等并行变更。提交清单和保护结果保存在本地验收产物。
- 安全部署摘要：`output/verification/tdesign-deployed-generative-ui/deployment.json`。运行镜像源固定42197daf；后续本验收文档提交只改知识记录，无需重建镜像。

## revision 61 真实生成与持久回放

在用户本人已登录的正式 HTTPS 页面、自己新建的未发布 Flow 草稿 `UI验收-生成式回放-20261029` 的“助手”面板中验证普通 `assistant_chat`。没有导出 cookie、伪造会话或拦截接口。只提交合成算术请求，调用 `fusion_ui_present__v1` 生成 Summary/Metric，值为79。

1. 真实模型调用生产工具后展示1张 artifact、0 fallback；1024/1440/1920三档均同样通过，数值79且文档无横溢出。
2. 硬刷新后打开助手历史，手动选回该会话，同一个 artifact ID 再次呈现1张卡。默认新建会话属于既有交互，不声称自动恢复选中。
3. 只读 PostgreSQL 验证 `turn.succeeded` 成功事件已持久化1个 `uiArtifacts`，其 toolCallId 与 DOM 一致：`toolu_4351b83b88f24aa28fe6a659`；Turn 为 `agent-turn-28a68faa76741a05691d288a27e97981`，conversation 为 `chat-7517721b29204c5cfc3f4c50`。

完整证据目录为 `output/verification/tdesign-deployed-generative-ui/`，包含 `report.json`、`persisted-event.json`、`stored-ui-candidate.json`。后者 SHA256 为 `de36273a537d6dea2ec2f5f20176b43cc5882e6cf23ae6385d3e3f6a5aca9031`，是从 JSONB 规范化序列化的存储候选，不冒充原始 wire bytes。

这条真实链路覆盖“模型 → 工具 → 远程双层 MCP → Worker → 数据库事件 → 正式前端 → 刷新历史”。临时 Sidecar 无持久历史；其他 ACP/群入口拥有各自代码、race/组件与浏览器 fixture 证据，仍按上述资源缺口保留真实业务验收边界。验收产生的自有 Flow 草稿与合成助手历史保留、未发布 Flow 或触发外部业务。
