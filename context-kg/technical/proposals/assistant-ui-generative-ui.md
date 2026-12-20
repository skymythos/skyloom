---
type: Technical Proposal
title: 保留 assistant-ui 的生成式 UI 接入方案
description: 在 Fusion 自有消息和执行状态上增加工具卡与组件目录生成界面，并用 TDesign 实现视觉组件。
tags: [assistant-ui, generative-ui, tdesign, agent-chat]
status: draft
updated: 2026-10-28
sources:
  - id: current-thread
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-thread.tsx
    title: 现有 ExternalStore 呈现
  - id: current-composer
    resource: ../../../components/console/web/src/components/assistant-ui/assistant-composer.tsx
    title: 外部受控草稿和发送保护
  - id: pinned-react
    resource: https://www.npmjs.com/package/@assistant-ui/react/v/0.15.31
    title: 当前固定 React 发布包
  - id: primitive
    resource: https://www.assistant-ui.com/docs/tools/generative-ui-primitive
    title: 组件白名单与生成式消息 Part
  - id: present
    resource: https://www.assistant-ui.com/docs/tools/generative-ui
    title: 组件目录和 present 工具
  - id: tool-ui
    resource: https://www.assistant-ui.com/docs/tools/tool-ui
    title: 工具调用和数据 UI
---

# 结论与选型

2026-10-29续作已确认Task完整工具正文可承载版本化JSON，并接入授权展开后的只读回放；实现证据与其余入口缺口见[main续作验收](../research/tdesign-main-completion.md)。不再把所有入口一概描述为“无持久载体”。

按用户确认的最新路线，聊天保留仓库现有 `@assistant-ui/react`。方案保留 assistant-ui 的消息/Composer 原语和 ExternalStore 桥，继续使用 ChatPromptInput，采用 TDesign 基础控件实现聊天内部的按钮、表单和业务卡。TDesign Chat 不再是聊天替换目标。

assistant-ui 支持两类生成式 UI：已知工具绑定预定义 React 卡片；模型或后端给出 JSON 组件树，由登记的组件目录渲染。前者适合现有工具、审批和问答，后者适合动态摘要、比较、报表和状态视图。支持生成式 UI 不代表 Fusion 已接入这些能力。

# 固定版本证据

当前 `package.json` 锁定 `@assistant-ui/react 0.15.31`；pnpm lock 对应 `@assistant-ui/core 0.3.31`。下载固定 React 发布包核对 `dist/index.d.ts` 与 `dist/primitives/message.d.ts`，已确认导出：

- `MessagePrimitive.GenerativeUI`、`GenerativeUIRender`、`GenerativeUIRenderError`。
- `GenerativeUIMessagePart`、`GenerativeUINode`、`GenerativeUISpec` 和组件 registry 类型。
- `defineToolkit`、`externalTool`、`Tools`、`DataRenderers`，以及兼容 API `makeAssistantToolUI/makeAssistantDataUI`。

因此无需仅为寻找原生生成式消息入口而先升级 React 包。同时解包核对 core 0.3.31 的声明；真正接入仍须类型检查和浏览器行为验证；公开导出不等于现有 Fusion renderer 已使用。

独立包 `@assistant-ui/generative-ui 0.0.8` 提供组件目录与 `present` 路线；其 peer 声明包含 React 18/19、`@assistant-ui/react ^0.15.0` 和 Zod 4。它当前不在 Fusion 依赖中。声明兼容不能当共同构建成功，落地时锁定实际依赖，不直接执行 registry CLI 覆盖现有 UI。

当前 assistant-ui 自身仍有 Radix 相关传递依赖；保留它时不能承诺最终 lock 内“完全没有 Radix”。全站迁移目标应约束业务层通用控件和直接使用，审计实际产物后保留库内部必要依赖。

# 交付范围与三种接入路径

| 路径 | 产出者与内容 | Fusion 接入方式 | 优先级 |
| --- | --- | --- | --- |
| Tool UI / Data UI | 工具 args/result 或后端命名数据 | 按 toolName/data name 登记已知 React 卡；卡内用 TDesign | 首批，接现有工具/审批/提问 |
| 原生 GenerativeUI Part | 后端提供 `generative-ui` spec | ExternalStore convertMessage 投影，明确挂载 primitive | 第二批，优先只读动态视图 |
| `present` 组件目录工具 | 模型调用工具组合目录内组件 | 新增 Go runtime 工具/结果与续跑桥，复用或转换目录 schema | 有模型自主布局需求时再引入 |

官网区分原生 primitive 的嵌套 `component/props/children` 结构与 `present` 的目录树结构，不能互换，也不能未经转换按同一个 schema 持久化。原生 primitive 的交互能力有限，业务操作优先用 Tool UI 的显式回调，不能假定 JSON 中写一个按钮就有可执行动作。

# 目标结构与呈现入口

```text
Fusion Message/Turn/工具结果/领域事件
          ↓ 原有查询、SSE快照与恢复
外部 store + 纯消息投影（稳定 ID）
          ↓
assistant-ui ExternalStoreRuntime
          ↓
消息 Parts：Markdown / 工具卡 / Data UI / GenerativeUI
          ↓
Fusion 领域组件目录（内部用 TDesign）
          ↓ 用户显式操作
原有授权、revision、幂等命令和状态确认
```

当前 AssistantThread 通过 AssistantMessages 将原业务 item 交给调用方 renderer，不会自动为每条消息渲染全部原生 Parts。需增加集中式消息 Part 渲染入口；不能只在 getMessage 中加入 spec 就认为它可见。优先在现有 MessagePrimitive.Root 下组合 text/tool/data/generative renderer，保留卡片与原生 Part 的稳定映射，防同一工具结果展示两次。

Task 虚拟化继续沿用 AssistantMessage 按稳定消息 ID 绑定；群聊 `joinStrategy: none`、具名作者/来源/audience 不变。历史恢复时登记相同组件 registry，使旧工具卡能够回放，而不是仅在当次调用组件挂载时注册。

# Tool UI 接入

将真实工具调用映射为 tool-call Part，保留 toolCallId、Turn、工具名、args、result、运行或失败状态。非工具的计划/交付事件使用 Data UI 或现有领域块，不伪造成工具调用。

只为已有工具结果登记呈现能力，禁止挂载卡片自动重跑工具。工具执行仍由 Fusion 后端负责。`externalTool` 表达执行在外部的语义，具体 toolkit/config 写法须依据固定包核实；不为了照抄 `use generative` 示例引入 Node 服务端取代 Go 后端。

审批、提问、选择表单保留 request/question ID、scope、revision、权限和一次性消费。点击后调用现有 API，等待权威事件/查询确认；409 刷新、403 显示限制、超时结果未知先查询。库的 addResult/resume 不是后台审批凭证。禁止把同一回应既发 Fusion API 又通过另一套工具循环重复执行。

# 动态组件树接入

建议新增版本化自有 envelope（目标合同，不是当前 API）：`schemaVersion`、artifact ID、来源 Message/Turn、组件目录版本、spec、内容 revision。必须沿用当前权限和持久化边界；实施前检查现有工具结果/内容产物能否承载；缺少持久来源时G2生产接入暂停，独立评审最小协议扩展。不要仅将 JSON 放浏览器内存而声称历史可回放。

前端消费流程：检查版本和大小 → schema 校验 → 组件/props 校验 → 校验稳定节点 key → 在 GenerativeUI ErrorBoundary 下渲染。V1仅接受完整合法spec：工具参数可以继续流式显示进度，但半截JSON不挂载组件树，保留上一版或占位。终态失败提供文本摘要；经权限允许时查看原始结果。增量树协议留待后续单独验收。

初始目录建议控制在稳定组件：Summary、Metric、Status、KeyValue、ResourceList、Comparison、Evidence、Timeline、Progress。目录组件包装 TDesign，props 限制为领域所需数据。交互式审批/确认先走 Tool UI；动态图表按已有可用可视化库单独评估，TDesign 本身不等于图表引擎。

不直接将整个 TDesign export 注册成白名单，也不把任意 props 透传给 DOM。需校验枚举、文本、资源身份和 URL；设置节点数、层数、文本大小上限，拒绝事件代码、动态模块名和任意 HTML。官方白名单只限制组件名称，不会替 Fusion 校验所有 props。这些校验保证模型输出始终是数据，后端授权仍管动作。

目录版本与内容版本分开：旧消息保留可重放目录版本，组件升级提供版本适配或受控回退。当前卡片不支持的版本显示摘要/不支持状态，不能让一条历史结果导致整条 Thread 崩溃。

# present 与 Go 后端的边界

官方 `present` quick start 走前端工具，浏览器返回结果后模型才继续；示例 `sendAutomaticallyWhen` 与 AI SDK 路由是其运行路径的一部分。Fusion 现有 ExternalStore 不能仅安装包就自动获得这条工具循环。

若选择 present，需明确工具 schema 如何进入 Pi/Codex/Claude 等当前实际 runtime、目录如何声明、浏览器未打开如何处理，以及返回结果/恢复如何绑定原 Turn、幂等防重和权限。推荐先验证后端生成自有结构化展示结果的路径，利用原生 primitive 呈现，避免让后台 Agent 等待浏览器渲染才结束。未来如确需前端工具交互，按独立协议扩展实现，不能在 UI 回调中假造执行成功。

# V1详细合同与模块边界

## 1. 数据所有者与实现位置

| 数据/行为 | 权威 | 首批实现位置 |
| --- | --- | --- |
| Message/Turn、工具调用结果、用户问题/审批 | 既有后端 | 沿用既有 API/SSE 与领域服务 |
| SSE cursor、HTTP快照合并、重连 | 现有客户端查询和投影 | `lib/chat-event-projection.ts` 及既有订阅，不重写 |
| scope、外部草稿、引用、附件 | 原入口和store | `AssistantComposer`、`ChatPromptInput`、既有draft-transfer |
| 消息Part转换与渲染 | 前端纯展示适配 | 优先扩展 `components/assistant-ui`，不先创建第二套聊天Runtime |
| 组件目录、schema、展示动作 | 新增展示模块 | 建议 `components/assistant-ui/generative-ui/` 下按真实职责分文件 |
| 语言、主题、密度 | 原应用provider/token | TDesign共享控件及应用级主题适配 |

建议新增 `contract.ts`、`validate.ts`、`registry.tsx`、`message-part.tsx`、`fallback.tsx`。若只有一个入口，先将转换写在既有消息适配旁；多入口确需共享时再提取。展示模块不暗读当前用户/workspace来拼API，不创建新QueryClient或Router。

## 2. 版本化展示Envelope

以下是**拟议的前端展示合同**，不是当前后端JSON格式；宿主从已授权消息/工具结果填充source，模型只能提交spec候选和可选summary。不能接受模型自行声明source/revision来获得权限。

```ts
import type { GenerativeUISpec } from "@assistant-ui/react";

type UIArtifactView = {
  schemaVersion: "fusion.ui/1";
  artifactId: string;
  source: {
    scopeKey: string; // 由宿主按既有scope规则构造，不接受模型自报
    workspaceId: string;
    conversationId?: string;
    messageId: string;
    turnId?: string;
    toolCallId?: string;
  };
  catalogVersion: "fusion.console/1";
  contentRevision: number;
  summary: string;
  spec: GenerativeUISpec;
};
```

source.scopeKey复用实际入口的完整隔离键，包括适用的environment/project/topic/generation/Task Attempt等，不用示例中的可选conversationId取代它；授权主体仍来自当前认证上下文。artifactId 必须来自持久消息中的稳定工具调用/内容产物身份；已有工具结果可用固定派生规则形成可重放ID，不能每次render随机生成。contentRevision仅表示同一展示结果的版本顺序，不是审批revision，也不是SSE cursor。时间戳/索引不作为有序revision替代。

V1可直接从已有工具输出构造该视图，不要求将整个Envelope再存一次。**持久化的是可重建它的原工具结果/内容，且必须包含spec与目录版本，或有等价的固定版本来源。** 若当前载体缺少任一项，不声称动态UI历史回放已完成；P0输出明确缺口，生产动态UI暂停该批接入，单独评审最小协议扩展。通用UI迁移和已知工具卡可继续。

旧普通消息没有此Envelope时完全沿用原renderer，不从自然语言或任意Markdown代码块猜测生成UI。只解析明确命名且符合版本合同的内容。

## 3. 组件目录V1

| 目录组件 | 最小数据合同 | 主要实现/限制 |
| --- | --- | --- |
| Stack / Row | children、有限gap/对齐枚举 | Tailwind布局；限制列数和深度，桌面窄容器可换行 |
| Summary | title、text | 有限文本和语义层级；无任意HTML |
| Metric | label、value、unit、tone枚举 | 值展示，不从模型字符串推断实际费用/状态 |
| Status | label、tone枚举 | TDesign Tag/Badge；模型文本不可冒充授权或成功结果 |
| KeyValue | 稳定key的items | 产品只读字段样式，键和值可换行 |
| ResourceList | 稳定资源ID、label、description、资源类型 | TDesign列表；资源引用需重新按当前权限解析 |
| Comparison | 稳定行列ID、title、文本cell | TDesign Table，只读；表格内部滚动，不接受任意cell代码 |
| Evidence | 已授权引用ID、label | 宿主解析引用，模型不给任意内部URL |
| Timeline / Progress | 稳定step ID、文本、实际可用状态 | TDesign Steps/进度展示；未知状态明确标识 |

“生成式”既包括后端选择固定模板，也包括模型从同一目录自由组合；后者不必依赖官方present工具。只要当前Agent可产出符合此schema的结构化工具结果，前端即可呈现。若runtime不能提供结构化结果，先保留Tool UI，不能靠解析自由文本声称支持。

V1不引入动态代码、任意网页、自由表单提交或全量TDesign组件反射。用户输入和审批继续使用预定义Tool UI，避免动态树同时承担持久业务表单。

建议边界初值：解码后UTF-8载荷128KiB、节点256、树深12、单文本32KiB。数字是本方案推荐的工程限制，须在P0用真实摘要/表格调整；前端目录schema及限制固定发布；已有后端结构化spec生产者可复用同版本校验，不为前端展示Envelope另行要求后端实现或发布，超限返回可理解摘要，不能悄悄截断证据后声称完整。

## 4. 稳定身份、版本和局部状态

同artifact的每个组件节点必须有显式稳定key，兄弟节点不得重复；纯文本叶子随所属节点更新。模型可提出key，但宿主校验唯一性，更新时保留已有节点身份。不能按正文hash或数组索引造key，否则每个token/排序都会remount。

同artifact只接受更高contentRevision的完整合法快照；相同revision重复到达不重挂载，低revision忽略。revision相同而内容冲突记录协议错误并保留最后合法版本。删除节点即新快照不再包含该key；改变组件类型视为替换，不能保留不兼容输入状态。

展开、选择等临时状态按artifact+node ID管理。交互式Tool UI草稿按原scope/request store存放，虚拟列表卸载后恢复；不能认为React key能跨卸载自动保状态。scope切换隔离旧订阅和请求，新来的原会话更新只写回原查询键。

## 5. 动作与权限

只读生成树V1只提供展开/分页等本地动作和已授权资源导航；导航通过具名资源引用解析。后端写操作和审批通过已知Tool UI与显式回调执行。

拟议宿主动作合同：`sourceScope + messageId + toolCallId/requestId + expectedRevision + commandKind + validatedInput`；字段由当前权威领域数据绑定，模型生成的payload只能填允许的用户输入。每种commandKind映射已存在命令函数，不接受任意endpoint/method/JS字符串。无对应命令的动作不渲染为可执行按钮。

调用前验证可用能力；服务端仍复验权限和revision。request中禁用同一动作；409重新查询后让用户决定，403明确限制，网络超时先查原幂等结果。库addResult/resume如需使用，只在原领域回执确认后做一次适配；不能同时驱动两个执行循环。普通工具结果卡回放不注册自动执行handler。

## 6. 失败与未知状态

| 条件 | 呈现与允许操作 |
| --- | --- |
| args还在流式生成/JSON未闭合 | 已有工具进度或骨架，不挂载动态树、不启用动作 |
| 后端明确running但无result | 显示进行中，取消能力按原Turn判断 |
| 无result且无权威执行状态 | 显示状态待确认，只读；不能推成running/成功 |
| 网络断开但Turn仍可能执行 | 保留最后结果并标注连接状态，按原流程恢复 |
| 后端取消/失败 | 显示真实终态与原重试入口，UI渲染失败不自动重试Agent |
| schema无效/超限/未知组件 | 阻断本artifact渲染，展示摘要和诊断编号，消息其他块仍可读 |
| 历史结果不可用/已清理/权限撤回 | 显示不可用或受限，不重跑工具、不泄漏旧缓存正文 |
| 旧目录版本不支持 | 受控版本适配或文本摘要，不能套新schema强行解释 |
| 单个组件React异常 | artifact级ErrorBoundary，恢复展示不触发业务副作用 |

诊断关联scope/message/turn/tool/artifact和目录版本，不输出敏感原始工具参数。记录解析失败、目录缺失、schema拒绝、回放失败与渲染耗时；使用现有日志/前端观测入口，不因UI迁移引入独立观测平台。

## 7. 首批交付与完成判定

- G0：固定版本下构造合法原生Part，真实AssistantThread/AssistantMessage可显示；未知组件可降级；测试只替换网络边界。
- G1：一个现有只读工具结果使用TDesign卡，刷新/重复事件/历史回放均不重执行；这是Tool UI完成。
- G2：一份结构化执行摘要或资源比较通过目录schema渲染，真实持久结果可重建，支持无浏览器在线的后台执行；这是只读生成式UI完成。
- G3：一张已有审批/提问卡走原revision命令，覆盖跨端已回应/失败草稿/权限撤回；不扩大动态树写能力。
- G4可选：引入官方present或前端交互工具循环，需独立实现runtime能力与断线恢复，再谈双向生成式表单。

G0的fixture不替代G2后台输出和持久化证据；仅通过G1不能称已支持模型自由生成组件树。全站TDesign迁移完成不等待G4。

# 试点与验收

1. **已知工具卡**：在真实 Workspace Chat 将一个已存在工具结果用 TDesign 卡片渲染，历史刷新、流式更新、错误和重复事件均不重复执行。
2. **只读动态 UI**：通过真实消息投影呈现资源比较/执行摘要，先 fixture 再后端输出；验证嵌套 schema、未知组件/props、部分输出、旧版本和跨会话隔离。
3. **交互卡**：复用一张现有审批/问答卡，确认 revision、双端回应、失败恢复和主/Sidecar 草稿保持。
4. **可选 present**：只有前面验证通过且有自主布局价值时，才验证目录工具与 Go runtime 的完整调用/结果/续跑链。

前端验证包括固定包编译、相关 Vitest、pnpm check/build、production 浏览器1024/1440/1920（超宽加2300），主题/密度、长列表、Context、IME和浮层。真实后端权限/持久化/模型输出/断线回放需单独 E2E，不能用 fixture 冒充。

本轮完成官方文档与发布包导出核对，未修改生产代码、依赖和后端协议，未运行生成式 UI PoC。
