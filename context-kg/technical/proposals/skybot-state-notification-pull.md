---
type: Technical Proposal
title: SkyBot 状态变化通知与按需 Pull 设计
description: 用 SSE 范围变更提示、持久版本对账和查询协调替换 SkyBot 固定轮询，定义多副本、开发机事件源、授权和恢复合同。
tags: [skybot, sse, notification, pull, query, postgres, lifecycle]
status: stable
updated: 2026-11-11
sources:
  - id: http-contract
    resource: ../adr/http-query-command-api.md
    title: 现行 HTTP Query Command 与 SSE 合同
  - id: chat-queries
    resource: ../../../components/console/web/src/pages/workspace-chat-page.tsx
    title: SkyBot 查询、轮询与消息 SSE
  - id: shell-queries
    resource: ../../../components/console/web/src/components/product-shell.tsx
    title: 外壳环境查询和页面挂载
  - id: group-hints
    resource: ../../../components/control-plane/internal/transport/httpapi/groupchat/events.go
    title: 已有授权水位提示与 Pull 模式
  - id: local-events
    resource: ../../../components/control-plane/internal/bot/chat/local_conversations.go
    title: 开发机会话事件权威与读取边界
  - id: pg-listen
    resource: https://www.postgresql.org/docs/16/sql-listen.html
    title: PostgreSQL LISTEN 建连顺序与竞态
  - id: pg-notify
    resource: https://www.postgresql.org/docs/16/sql-notify.html
    title: PostgreSQL 事务通知语义
  - id: sse-reference
    resource: https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events/Using_server-sent_events
    title: SSE 单向事件、心跳与连接限制
---

# SkyBot 状态变化通知与按需 Pull 设计

## 1. 范围与结论

采用 **SSE 通知 + 现有 GET Pull**。通知说明哪个授权范围的数据发生变化，React Query 只重新读取受影响且当前使用的查询；写操作继续使用现有 Command API。健康、空闲时不周期读取业务列表。

2026-10-26 已按本篇合同实现并开展本地验证；架构选择见[ADR](../adr/console-state-notifications.md)，验收场景的唯一入口为[通知与恢复用例](../../quality/test-cases/console-state-notifications.md)。源码、本地测试、夹具浏览器与正式部署是不同证据，本次不推送或部署，尚未验证生产规模、真实模型/IM 或部署后业务 E2E。

SSE 适合当前服务端单向通知需求，也符合[现行传输 ADR](../adr/http-query-command-api.md)。WebSocket 继续服务 Terminal、IDE 等已有场景；本方案不引入第二套浏览器写命令协议。新增一个 Shell 级状态流，现有 Chat/Task 正文流按资源继续保留，不能将两者的连接数量混称为“全页面只有一条连接”。

首期覆盖 SkyBot 的环境、项目、会话目录、Thread 元数据、协作角色、Task 摘要、Serverless 目录。设置页和其他业务可后续采用同一能力，不能借此扩大成全平台消息总线重构。聊天增量正文仍直接消费原有领域流，不能每个 token 通知后 GET 整个会话。

实时语音及其状态 topic 已按[退役决策](../adr/skybot-realtime-voice-retirement.md)移除；下节保留改造前基线事实，不代表当前支持语音。

## 2. 改造前事实与依据（基线 e4ba04af）

| 位置 | 当前行为 | 设计落点 |
| --- | --- | --- |
| `workspace-chat-page.tsx:483/525/818/824` | voice/environment/serverless 每 5 秒，roles 每 2 秒 | 相应状态 topic 触发 Pull |
| `chat-project-navigation.tsx:31` | 项目、会话目录各每 5 秒 | 目录变更通知 |
| `product-shell.tsx:182`、`personal-setup-notice.tsx:12` | 同环境接口因不同 key 各自每 5 秒 | 统一用户级 key 和一个数据所有者 |
| `workspace-chat-page.tsx:617/1459` | Chat SSE 健康时停止快照轮询；必要事件补快照 | 保留增量与快照分工 |
| `http-api.ts:246` | SSE 固定 800ms 重连 | 统一退避、鉴权失败终止和取消 |
| `groupchat/events.go:19/47` | 已有通知 + Pull，但每连接每秒查询水位及授权 | 复用合同思路，不复制高频查询方式 |
| `bot/chat/postgres_repository.go:453` | 每 SSE 连接每 100ms 读 PG 事件表 | 后续改共享唤醒后读取原持久日志 |
| `bot/chat/local_conversations.go:385` | 非 CP 托管会话每 300ms 从开发机读取事件 | 需要开发机持久事件源与跨组件桥接 |

上述位置描述改造前行为。当前已替换 PG Chat 每100ms读取；新开发机运行时经state.snapshot能力协商后使用events.watch，明确不支持该操作的冻结旧运行时仍保留300ms兼容读取。每次正文SSE重连重新协商，网络故障、撤权和NotFound不触发兼容降级；本次不升级、删除或修改存量运行时镜像。原领域cursor和完整续传保持，群聊自己的每秒授权/水位读取不在本次范围。Thread工作面已接入通知模式，legacy才保留原增量轮询。原正文SSE的固定800ms重连已改为带jitter的指数退避，401/403终止，429遵守Retry-After。

## 3. 数据流与职责

```mermaid
sequenceDiagram
    participant W as 权威写入或后台状态更新
    participant D as PostgreSQL
    participant N as CP 状态通知模块
    participant F as Shell SSE 与刷新协调器
    participant Q as 现有 Query API
    W->>D: 同事务提交业务状态与 topic version
    D-->>N: COMMIT 后 NOTIFY 唤醒
    N->>D: 批量读取已提交 version
    N-->>F: state.changed（范围、版本、可选资源定位）
    F->>F: 映射 query key、合并、标脏
    F->>Q: Pull 当前可见且受影响的查询
    Q-->>F: 当前权威业务状态
```

- 业务模块拥有数据、权限、revision 与状态机；通知模块不修改业务状态。
- 通知模块拥有订阅、topic 版本、水位对账、唤醒、连接生命周期与背压；不接受浏览器指定任意数据库表、URL 或 query key。
- 前端 Query 层拥有缓存、失效映射与读取并发；组件声明需要哪些数据，不各自创建 EventSource 和定时器。
- 状态通知允许合并、重复和跳过中间版本；必须最终指出当前版本有变化。需要每条记录的聊天/审计仍从持久领域日志续传。

## 4. 持久版本与跨副本传播

新增窄模块 `internal/notification`，`console_state_versions` 以 `(topic, user_id, workspace_id)` 为键，值为单调 BIGINT；全库存储epoch与发布配置版本独立持久保存。固定topic定义四种范围：user、user_workspace、workspace、global；空user/workspace列表示该维度不适用。主体与Workspace是全局稳定身份，连接始终重新授权其组织和成员关系。不能由客户端创建任意topic，也不把通知版本当资源CAS revision。

个人环境采用user范围，私人会话/项目/角色采用user_workspace，Task摘要和Serverless目录沿当前API采用workspace范围。每次连接只读取当前主体可见的向量，不因同用户就混入另一Workspace分区；通知仅含topic水位，不广播私人资源ID。

### 权威写入

同一 PG 事务执行业务写入、相关 topic 的原子 `version = version + 1` 及 `pg_notify`。多 topic 按固定键顺序加锁，避免交叉更新死锁；事务回滚时三者均不可见。只在影响读取结果的变化时递增，幂等重放、相同状态重复保存和心跳不递增。

PostgreSQL 在事务提交后投递通知，且 LISTEN 初次启用存在竞态，因此每 CP 实例先提交 LISTEN，再读取初始版本。[官方 NOTIFY](https://www.postgresql.org/docs/16/sql-notify.html)、[官方 LISTEN](https://www.postgresql.org/docs/16/sql-listen.html) 是该时序的依据。

通知 payload 默认只携带有限范围键作为唤醒，不携带正文、凭据或业务参数；可选精确优化允许附加该事务提交的 topic version 和最多 32 个资源 ID。实例只有证明自上次已发版本至当前版本的全部变更定位均连续完整时才能使用资源 ID 并集；漏唤醒、跨版本合并缺口、无 ID 或超限一律降为 topic resync。首版可全部使用 topic 失效，精确定位不是正确性的前提。每个 CP 实例用一条专用数据库连接 LISTEN，不能每个浏览器独占 PG 连接，也不能经过会丢失会话状态的事务池。实例 A 处理写入、实例 B 承载 SSE 时依然有效，不依赖 sticky session。

NOTIFY 是加速信号；`console_state_versions` 才是可恢复依据。实例 Listener 重连后重新读取其活跃订阅版本；此外每实例每 30 秒批量对账去重后的活跃 scope/topic，防止漏唤醒后浏览器长期停留旧值。该检查不执行业务列表查询，其开销由活跃范围数决定，不按 SSE 连接数重复扫描。批量、分页、单次并发和订阅数必须有上限，实际阈值在压测后确定。

不新增可重放每次变更的通用日志：本需求只要求最新状态，持久版本足够恢复“发生过变化”。版本记录无历史保留窗口；账号/Workspace 删除按生命周期清理，重建记录必须换 epoch。不能仅使用内存 Pub/Sub 或事务提交后另行尽力写通知。

### 开发机与其他异步源

SQLite/开发机提交无法和 CP PostgreSQL 做单事务。本地业务表trigger同事务维护持久source epoch及Workspace内topic水位，数据库驱动只在成功提交后唤醒等待。现有受owner/runtime generation保护的RPC新增完整快照与最长25秒等待操作；无变化时只读水位兜底，不读业务列表。

控制面每个活跃user/Workspace共享一份跟随：先读完整基线，再等待变化，以`source epoch + runtime generation + source version`摘要经Observe在单一PG事务更新持久投影与通知版本。相同摘要不递增。此实现不对每个中间业务事件发ACK；当前需求只恢复最新状态，因此每次连接、来源重连和新代次都重新取权威完整基线，覆盖旧代次已提交但未通知的变化。RPC返回前再次核验当前权限与runtime generation，旧发送者不能恢复通知能力。

首个scope订阅等待首次基线/能力协商完成后返回Initial；早期缓冲中的旧模式不能在Initial之后回放。基线失败保持legacy，最后订阅离开取消共享等待。正文另用事件等待操作，保留原cursor、256条与8MiB分页预算；普通token不递增目录topic。

环境命令/生命周期通过PG事务trigger通知；Provider派生就绪与健康由已有集中健康协调器接入显示摘要Observe，排除探测时间/活动心跳字段，不新增每SSE连接探测。该观察沿现有15秒周期，Task摘要沿现有5秒后台协调；这两段延迟不能宣称达到1秒。容器日志和单次Pod Ready不代表业务验收。

## 5. 浏览器协议

建议新增 OpenAPI operation `console.state.events`：

```http
GET /api/v1/console/state-events?workspaceId=w_1
Accept: text/event-stream
Last-Event-ID: <opaque-checkpoint>
```

用户、Organization、scope 和允许 topics 由认证 Principal 与服务端注册表派生；客户端仅选择已有权限的 Workspace。首期连接接收有限 SkyBot topics，前端注册表控制实际 Pull，不额外建立任意订阅写接口。切换 Workspace 时取消旧流并建立新流；user scope 数据不因切换 Workspace 重建缓存。

SSE 数据沿用 `eventId/type/resourceId/revision/payload` 外壳。此处 revision 是 topic version，编码为十进制字符串以避免 JavaScript 整数溢出；与旧业务流不同的类型在新 schema 中声明，不能修改旧协议含义。

```text
id: <opaque-checkpoint>
event: state.resync
data: {"eventId":"<opaque-checkpoint>","type":"state.resync","resourceId":"workspace:w_1","revision":"0","payload":{"topics":["chat.conversations"],"epoch":"e_1","configEpoch":"1:1","versions":{"chat.conversations":"73"},"modes":{"chat.conversations":"notification"}}}
```

首版实际协议采用 `topics: string[]` 批量粗失效，每帧同时携带完整 `versions/modes/epoch/configEpoch`，不发送resourceIds。精确资源定位留待能证明连续覆盖时演进OpenAPI。删除同样失效，最终不存在/不可见以GET的404/403为准。

checkpoint 是固定 schema、scope 指纹、epoch/version 向量的 opaque 编码，最大 8 KiB，不含 Secret。它不是授权凭据；服务端始终重新授权，不能按 token 中的 user/Workspace 选择订阅。非法格式返回 400；格式合法但 scope/epoch 不匹配则发送 `state.resync`。

新流需要独立 checkpoint decoder；现有 `sse.ParseLastEventID` 只接受数字，不能直接复用。既有 Chat/Task cursor 协议保持。checkpoint 的语义是“客户端已记录失效范围”，不是“业务 Pull 已成功”，也不承诺重放每个中间事件。

| 事件 | 服务端行为 | 客户端行为 |
| --- | --- | --- |
| `state.ready` | 已注册监听且完成版本对账，发送当前向量 | 无 checkpoint 的初次连接将所需缓存标脏；有 checkpoint 且版本一致时不 Pull |
| `state.changed` | 发当前 topic version，携带可用资源定位 | 标脏匹配查询，合并后 Pull |
| `state.resync` | 首次/版本恢复无法精确定位、scope 或 epoch 不符 | 对受影响 topic 的活跃查询补快照；非活跃仅标脏 |
| `state.mode` | ready 时发送共享发布配置的 epoch 和 topic 模式；撤销模式立即发出，同一连接不续长有效期 | 只更新刷新策略，不拉业务数据；通知模式最长有效至本次连接请求发起后的 60 秒，到期回到 legacy 的受限恢复策略 |
| `state.access-revoked` | 当前身份或 Workspace 权限失效，关闭连接 | 立即取消请求、删除受影响缓存并更新访问状态 |
| `: keep-alive` | 每 15 秒 SSE 注释，保持链路 | 不触发任何业务 GET，不推进 checkpoint |

重连时逐 topic 比较客户端向量和当前数据库版本，只补发变化 topic 的 `state.resync`；客户端版本高于服务端同样 resync，不能忽略。先注册实例内订阅再读取版本，连接初始化期间收到的唤醒必须在 ready 后再次对账，保证快照与监听之间没有空窗。合并多个 topic 的 checkpoint 只能包含已发送或同一帧覆盖的版本，不能提前确认尚未通知的 topic。

## 6. 前端连接与刷新协调

在认证 Shell 内建立 `ConsoleStateProvider`，生命周期绑定 `(userId, workspaceId)`；组件用统一 query options/key 工厂注册依赖，Main、Thread、全局助手、侧栏共用同一状态连接。每个注册项绑定当前 principal scope；切账号取消并清理前一主体的查询，切 Workspace 取消旧分区请求并清掉订阅，旧异步响应不得写入新主体/分区。首期不做跨标签页 leader election，每标签页最多一条状态流；部署验收须检查 HTTP/2 与并发领域 SSE 的连接预算。HTTP/1.1 多标签限制是后续采用 SharedWorker 的触发条件，不宣称 SSE 连接无限。

沿用 fetch 流与 AbortController，解析 comment/event/id/data，增加 checkpoint 和 schema 校验。统一指数退避并加 jitter：以 1/2/4/8/16/30 秒为上限阶梯，稳定接收 30 秒后重置；429 尊重 Retry-After，401/403 停止自动重连并处理身份，协议不兼容停止重试并提示刷新。心跳超时 45 秒进入重连，不再每 800ms 请求。

为使灰度回滚不依赖浏览器收到模式帧的时间，首期通知模式采用有界连接授权：客户端在 fetch 发起前记录单调时间 `connectStartedAt`，本连接模式一律在 `connectStartedAt + 60s` 到期，任何延迟帧不得延长。正常在 45–55 秒带 jitter 重新建连校验模式、身份和版本，属于预期轮换，不进入故障退避；版本相同不触发业务 Pull。模式帧带配置 epoch，旧 epoch/旧连接帧不能恢复已撤销模式。页面从隐藏、休眠或 bfcache 恢复时废弃旧连接模式，重新握手后再接受通知；不得依据可能暂停的旧计时器延长有效期。首期代价约每分钟一个状态流建连，后续优化长连接租约需另有可靠过期协议，不能从收到续租帧起算。

### 查询映射

| topic | 精确失效目标 | 生产者必须覆盖 |
| --- | --- | --- |
| `environment.personal` | 统一 `personalEnvironmentKey(userId)`，环境可用性派生 | 创建/启动/停止/删除、后台 reconcile、连接代次与就绪变化 |
| `chat.projects` | 当前 Workspace 项目目录、涉及项目详情 | 创建/重命名/删除、绑定与主会话变化 |
| `chat.conversations` | 会话目录；必要时对应会话快照 | 新会话、重命名/删除、列表展示状态和更新时间变化 |
| `chat.threads` | 对应项目 Thread 列表及详情 | 创建、状态、只读/交付、Workspace 准备结果变化 |
| `chat.roles` | 对应 conversation 的角色状态与协作摘要 | 推荐/确认/派发、后台完成、退出和撤销 |
| `tasks.summary` | 当前Workspace任务列表与对应摘要 | 创建、状态转换、用户待办变化；不按工具 chunk 递增 |
| `serverless.functions` | 函数目录 | 配置/启停/删除；执行状态由对应运行 topic 承担 |
| `access` | 取消并清除受影响缓存，重算访问状态 | 用户停用、成员/资源权限撤销、会话失效 |

每个 topic 在移除 interval 前都要有“API 写入、后台任务、IM/其他入口、Runner、删除/权限变化”覆盖清单。细节查询只在资源 ID 可用时精确匹配，否则同 topic 的活跃消费者补拉；筛选列表可能因创建/删除改变成员，必须失效相关列表的全部已缓存筛选/分页，不能只更新当前包含该 ID 的列表。

### Pull 的并发与竞态合同

1. 每个 canonical query key 只允许一个在途读取。同 key 的多个组件共享一次请求；先统一环境查询的 user scope key，不能保留多个 interval 观察者。
2. 通知在 200ms 窗口内合并；高频持续变化的同 key 最多每秒启动一次状态 Pull，停止变化后执行尾部刷新。`access` 撤权立即处理，无去抖。
3. 为每个 key 维护本地 `dirtyEpoch`。开始读取时记录 epoch；读取期间又收到通知，即使当前请求成功，也不能清掉新 dirty，结束后补一次尾部读取。通过 queryFn 包装层捕获开始代次，不依赖 `invalidateQueries` 默认取消行为推断请求已覆盖事件。
4. 初次 GET 与 ready 对账交错时也遵守上一条；可多一次初始化补拉，不能为了去重留下首次加载空窗。Query 注册晚于通知时，利用 topic 最新水位使其首次读取，不丢失变更。
5. 本地 Command 返回完整实体时先写 Query 缓存并按明确依赖失效；对应通知与本地失效进入同一协调器合并。未能证明 mutation 响应覆盖新通知时允许一次补拉，不能只凭 requestId 丢通知。
6. 无观察者只标记 stale，不立即 Pull；重新进入按 stale 读取。CSS hidden 的全局助手历史面与不可见 inspector 必须显式注销观察/禁用读取，不能仅依靠 DOM hidden。
7. 临时读取失败保留成功旧数据和 dirty，显示同步异常；自动重试共享有限预算，遵循现有错误策略，不制造“失败→立即再拉”的忙循环。401/403 取消和清除，不能沿用旧权限数据。撤权/切账号/切分区时递增独立的 `accessEpoch`，读取开始捕获该值；即使底层不支持 Abort 或旧请求最终返回 200，queryFn 和 mutation 回调也必须在写缓存前拒绝旧 accessEpoch，防止清除后复活旧数据。它与表示普通变化的 dirtyEpoch 分开。
8. checkpoint 只在通知已校验并将失效范围记入内存后前进；dirty 直到匹配读取成功才清除。页面重载不恢复“已干净”的假设，首次重新对账。未知 topic/schema 不静默 ACK，进入兼容错误或受限全范围 resync。

### 生命周期与降级

状态为 `connecting → live → reconnecting/degraded`，另有 `suspended/offline/unauthorized`。无变化时 live 只收心跳，不读业务接口。浏览器离线停止重连；隐藏 30 秒后暂停本状态流和非必要 Pull，返回可见时重连并比较 checkpoint。Terminal、正文执行流有自身资源生命周期，不随本状态流关闭而取消业务执行。

连续连接失败超过 30 秒才进入 degraded：只对当前可见的动态资源做每 30 秒合并 Pull，配置目录不轮询，用户显式刷新仍可用；显示“同步暂不可用，数据可能延迟”。恢复 live 后立即停降级计时器、版本对账，再恢复通知驱动。页面内始终只有一个降级调度器；不能让旧页面的 interval 与它叠加。

默认 Query 的 focus/reconnect 也需统一：本次迁移的 queries 由状态管理器在恢复时统一对账，避免各组件同时 refetch；不改变未迁移业务的全局默认行为。`staleTime` 只决定缓存新鲜度，不能承担通知机制。

## 7. 授权、背压和一致性边界

- 建连实时授权；分发前按 scope 与资源可见性过滤，私人 ID 不进入共享帧。GET 永远重新授权，浏览器不能因收到通知得到新权限。
- 权限变更与通知版本同事务，连接收到撤权后立即断开；另每实例每 15 秒批量复验活跃主体及成员资格。复验失败暂停敏感通知并关闭相关流，不把故障当作仍授权。最多 5 分钟主动轮换连接重验 session-cookie；正常恢复比较版本，不强制刷新无变化数据。会话撤销必须有及时通知或等效服务端会话复验，不能只依赖 5 分钟轮换。
- 每连接写入有 deadline 和有界合并缓冲；普通 topic 保留最高版本及完整连续区间的资源 ID 并集，无法证明完整或队列溢出时退化为 topic resync，不能以“最高版本 + 最后一个资源 ID”跳过其他资源；还不能写出时断开，由重连恢复。慢连接不阻塞业务事务或其他客户端；撤权信号优先且不可丢。
- 版本对账和状态 Pull 从能看到已提交写入的权威库/服务读取。若使用只读副本，需提供“至少覆盖通知版本”的读取屏障，否则不能把落后响应记成已同步。
- 通知只保证最终发现最新状态，不替代命令幂等、领域 revision/CAS、审计、队列状态或执行 ACK。100 个中间状态可合并成一次 Pull，100 条聊天消息不能因此丢弃。

## 8. 实施拆分与切换门槛

| 阶段 | 修改范围 | 完成条件 |
| --- | --- | --- |
| P0 合同与覆盖 | OpenAPI/生成客户端、topic/key 注册表、生产者清单与测试设计 | 每个拟迁移 key 有权威写入、作用域、失败和恢复用例 |
| P1 控制面通知基础 | `internal/notification`、PG migration、窄事务接口、SSE Adapter、bootstrap | 双实例/回滚/LISTEN 中断/版本对账/授权通过；先不删除旧轮询 |
| P2 环境与目录切片 | Shell、配置提示、导航、Serverless；对应所有权威生产者 | 统一 key，逐 topic 达到覆盖门槛后关闭该 key 所有旧 interval |
| P3 会话运行状态 | roles、Thread、Task、准备状态；开发机持久变更桥接 | 后台和 IM 入口、Runner 重启补传、旧代次拒绝通过后移除相关轮询 |
| P4 正文流内部优化 | 保留 Chat/Task SSE cursor，只把 CP 100ms/开发机300ms读取改为事件唤醒 | 持久日志缺页、重复、跨实例、慢消费完整性测试通过；不影响 token 实时展示 |

上述阶段本轮按实际生产者逐项实现；准备过程的 `useConversationPreparation` 仍仅在preparing时每1.5秒读取，群聊的独立水位/授权循环也保留。不能因此宣称全站、所有内部状态协调均无周期读取。

先加表与生产者，再灰度客户端按 topic 切换。所有能写入该topic的CP副本、后台任务、IM/Runner生产者都达到能力门槛后，服务端才在ready中宣告该topic为notification；实现以共享producer_ready与operator enabled双门槛限制scope动态提升；未覆盖或回滚状态宣告 `legacy`，客户端对应 key 使用原恢复策略。迁移期间每个 key 只有一个刷新策略所有者，新通知模式启用后关闭其全部旧 interval，不能两个调度器同时工作。

后端回滚必须先在所有 CP 实例采用的共享发布配置中撤销 topic 能力、发送 `state.mode`，并确认所有实例的新建连接都不再签发通知模式，然后等待 60 秒再退生产者/服务。客户端有效期绑定 fetch 发起时刻，该时刻早于服务端签发，所以延迟到达的旧 ready/mode 帧不能把有效期延长到回滚后；不把“服务端发出帧”当成浏览器已切换的证明。未确认全部实例撤销签发时不继续回滚。断到旧版本后新状态流 404 或握手不支持时也应显式进入 legacy 模式并提示状态，不永久等通知。能力协商属于此迁移的局部机制，不是全平台总开关；新增表保留、回滚不删业务数据。

实施文件边界：前端 `lib/console-state/{stream,query-registry,invalidation-coordinator}.ts` 与 Shell Provider；服务端 `internal/notification` 隐藏版本、分发与恢复，PG表生产者由事务trigger推进版本；环境和开发机摘要经 `Observe` 在同一投影事务内调用 `MarkChanged`。不从 Handler 补一次独立通知写入。上述模块已接入现有组合根。

## 9. 验收与证据

验收场景、边界与自动化映射已迁入[独立测试用例](../../quality/test-cases/console-state-notifications.md)，不再在技术方案复制第二份矩阵。运行结果记录在本轮任务Review；生产夹具证据只证明真实组件与查询行为，不代替真实后端业务。

建议目标：正常状态提交到界面收敛 p95 ≤ 1 秒；故障漏唤醒在 30 秒实例对账窗口加一次 Pull 内发现。两者都是待测目标，须记录环境、并发连接/活跃范围、负载和延迟分布，不能用静态检查证明。

指标至少包括连接与重连原因、变更提交到通知延迟、通知到 Pull 延迟、合并数量、dirty 重拉、degraded 时长、scope版本巡检SQL次数和原内部事件读取次数。指标不把 userId/workspaceId/conversationId 作为 label。验收必须同时比较浏览器请求与后端查询/Runner RPC，防止只把负载隐藏到 SSE 后面。

实施时执行相关 Go race/真实 PG、OpenAPI 漂移、前端计时器与真实父子组合测试、`pnpm check/build`；交互状态按项目桌面规范验收。部署与认证业务 E2E 单独记录。本次实现与本地验证不包含部署。

## 10. 发布前仍需核实

1. 目标部署各CP/Runner镜像都已具备对应生产者；混合版本期间禁用相关topic能力，先改共享配置、等待存量60秒能力过期，再回滚生产者。迁移回放不能重新打开operator禁用的能力。
2. 目标HTTP/2、代理idle timeout、flush/压缩、连接规模与PG专用LISTEN预算；本地夹具不证明生产连接容量。
3. 在真实登录、开发机和IM入口核对后台变化到页面的端到端延迟及恢复，分别记录已有Provider/摘要协调周期和通知后的延迟。

数据来源覆盖：生产getRoleAgentState经LocalRepository读取SQLite collaboration；协作运行摘要另读PG roots/delegations/outbox三表，已纳入同topic事务trigger。PG必要表/trigger缺失时producer_ready阻止外部基线错误提升。项目主会话绑定与目录读取同一SQLite projects文档，已有本地trigger覆盖。
