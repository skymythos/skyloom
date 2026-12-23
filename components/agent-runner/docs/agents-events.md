# Fusion Agents 统一事件流程

当前产品为 Fusion Agents，执行服务使用 Automation；下文 `/api/v1/cowork*`、事件 type/source 和签名 Header 是现有 Control Plane 客户端合同，不是 Runner 当前路由或目标模块命名。Runner 接线见 [Automation](automation.md)。

2026-09-09 实现：事件入口 → PostgreSQL 事件队列 → 订阅快照/输入映射 → 执行准入 → Run 队列 → Agent DAG → 终态事件 → 后续订阅或外部投递。Kubernetes CronJob 与 Webhook 一样，是外部事件生产者。

## 已实现边界

- Console 手动运行调用 `POST /api/v1/cowork-events/request-run`，携带 Idempotency-Key；返回持久化 EventReceipt，跳转事件队列页面。Runner 未配置也可接收事件，但不伪造 Run 或执行成功。
- 七个工作区接口由 OpenAPI 生成：request-run、subscription-save/list、event-list/get、delivery-list/retry。
- 旧 run-create 接口先入同一事件队列，尝试同步准入以兼容 Run 返回值；未准入时返回 503，事件不会丢失。新客户端必须使用异步 request-run，凭相同键查询回执，不应反复生成新键。
- 外部 `POST /hooks/cowork/<source-id>` 使用独立 HMAC 协议。租户、source、type 从受信任部署配置取值，请求不能覆盖身份或事件链深度。
- 订阅以 source/type 精确匹配，subject 可选；同一事件可匹配多个订阅。消费路由时冻结配置，每个事件/订阅 generation 只生成一个 route。订阅变更或停用会取消尚未准入的旧 route。
- 执行时重建当前用户权限、重新校验模型与能力；不保存管理员 Principal。subscription-save 的执行身份固定为当前调用者。
- 所有来源以 workspace + definition 事务锁统一准入；同一任务当前固定串行，后续事件保留排队，每 10 秒重试，24 小时后过期。不是 Kubernetes Job 的 Forbid/Replace。
- 事件消费与 Run 插入同事务；Run 终态与终态事件插入同事务。SKIP LOCKED 允许多进程消费并在崩溃后重试。
- Run 保存 eventId/correlationId/eventDepth；终态事件保留 causationId。深度达到 8 时不再向任务路由，但仍可结果投递；不宣称无限事件图无环。
- 外部投递冻结 payload，以独立 Worker 执行，最多 9 次自动尝试，记录每次 HTTP 状态。死信可人工重投一次；不重新执行 DAG。默认只发送事件元数据，导出结果字段必须显式配置。
- HTTPS、禁重定向、每次 DNS 解析后校验并直接连接公网 IP；不使用环境 HTTP proxy。回调签名使用同一时间戳协议。接收方应按 eventId 去重；2xx 只表示接收确认。

## 订阅示例

向 subscription-save 发送，使用工作区已登录身份：

```json
{
  "workspaceId": "YOUR_WORKSPACE",
  "expectedGeneration": 0,
  "subscription": {
    "id": "daily-report",
    "workspaceId": "YOUR_WORKSPACE",
    "generation": 0,
    "enabled": true,
    "source": "schedule:daily-report",
    "type": "schedule.fired",
    "definitionId": "YOUR_PUBLISHED_DEFINITION",
    "revision": 1,
    "createdBy": "",
    "inputs": {"language": "zh-CN"},
    "mapping": {"period": "scheduledAt"}
  }
}
```

inputs 为常量；mapping 为事件 data 内点路径，支持嵌套对象，不执行表达式或代码。输出是否符合任务参数 schema 在准入时校验。关闭订阅使用保存接口 enabled=false 与当前 expectedGeneration。执行身份撤销后不能启动新运行。

## 事件生产者配置

Control Plane 从 `FUSION_AUTOMATION_EVENT_SOURCES_JSON` 读取来源映射（实际 secret 由部署 Secret 注入，不提交 Git）：

```json
{
  "daily": {
    "workspaceId": "YOUR_WORKSPACE",
    "source": "schedule:daily-report",
    "type": "schedule.fired",
    "secret": "INJECT_AT_LEAST_32_RANDOM_BYTES"
  }
}
```

生产者 POST /hooks/cowork/daily 的 body：

```json
{"id":"generation:2026-09-10T01:00:00Z","occurredAt":"2026-09-10T01:00:00Z","subject":"daily-report","data":{"scheduledAt":"2026-09-10T01:00:00Z"}}
```

头 `X-Cowork-Timestamp` 为当前 Unix 秒；`X-Cowork-Signature` 是十六进制 HMAC-SHA256(secret, timestamp + "." + 原始 body)。时间窗口 ±5 分钟；重试保留相同 ID 和 body，重新生成签名时间。成功 202，重复载荷仍 202，相同来源/ID 不同载荷 409。不得把管理员登录 Cookie 发给生产者。

事件幂等范围是 workspace/source/id。手动 source 由服务端生成 manual:<actor>，cowork source 保留给运行时终态，外部配置不能占用。

## CronJob 生产者

`deploy/tools/automation/render-cronjob.py` 生成 Kubernetes List（不自动 apply），包含 CronJob、脚本 ConfigMap、ServiceAccount 与读取 Job 所需 RBAC。镜像必须固定 digest 且具备 Python 3 和时区数据库；当前 Fusion 镜像已确认 Python 3.13 可用。

```sh
python3 deploy/tools/automation/render-cronjob.py \
  --name daily-report --namespace YOUR_SCHEDULER_NAMESPACE \
  --cron '0 9 * * 1-5' --timezone Asia/Singapore \
  --url https://YOUR_CONTROL_PLANE/hooks/cowork/daily \
  --secret cowork-event-daily --image YOUR_PYTHON_IMAGE_AT_SHA256 \
  --data '{}' --generation 1 > /tmp/daily-report.json
kubectl --context YOUR_CONTEXT apply --dry-run=server -f /tmp/daily-report.json
```

明确验证后部署者 apply，Secret 必须在同 namespace 中存在且键名为 secret。使用专用调度 namespace；当前 Role 可 get 该 namespace 的 Jobs，不能放入跨租户敏感 Job 共用的 namespace。

Kubernetes >=1.32；计划时间从 Job 的 cronjob-scheduled-timestamp 注解读取，Job 名称从 Pod job-name 标签获取，事件 ID 使用配置 generation + 计划时刻，不能改用 Job/Pod UID。Dispatch Job 只等待持久化接收确认，不等待 DAG。生产者代码禁止 HTTP 明文和跟随重定向。

cron/timeZone、suspend、延迟期限通过 Kubernetes 管理。渲染时使用 generation 生成新的资源名；更新后必须停用/删除旧 CronJob 以避免两个生产者继续发事件。暂停仅停止未来外部事件，已经接收的事件仍按队列消费；若要停止准入同时停用订阅。此行为符合事件边界，不能将生产者暂停等同于清空已接收事件。

截图中的完整定时编辑表单、未来五次预览和自动 CronJob 调和尚未包含；当前提供可验证的生产者代码与配置清单生成器，订阅支持在事件页面添加，也可通过 API 管理。

## 共享通知连接

外发 Webhook 使用平台和 Workspace 两级通知连接。平台管理员管理平台连接，并明确授权全部或指定 Workspace；Workspace 管理员管理本工作区连接。普通成员只能查询当前工作区可用的连接选项，不获得 URL 或签名密钥。

- `GET /api/v1/notification-connections/list?scope=workspace&workspaceId=...`：管理员查询配置；平台查询使用 `scope=platform`。
- `POST /api/v1/notification-connections/save`：提交 `connection`、`expectedRevision` 和可选 `secret`。更新采用版本 CAS；省略密钥保留上一版本密钥，每个版本重新加密并绑定作用域、连接 ID 和版本。
- `GET /api/v1/notification-connections/usable?workspaceId=...`：查询可复用连接选项。

Automation 定义引用连接和导出规则：

```json
{"notifications":[{"connectionId":"CONNECTION_ID","events":["succeeded","failed","canceled"],"export":{"runId":"runId","summary":"conclusion"}}]}
```

连接的 `allowedFields` 限制可导出的源字段，节点结果可通过 `outputs.NODE_ID.FIELD` 选择。Run 准入冻结连接版本；地址或密钥轮换不改变已准入 Run 的目标。投递前再次检查当前主体、工作区授权、连接启用状态和导出范围；禁用、撤权或收窄字段权限会阻止后续派发。连接 URL 和密钥不进入普通 Run 查询，签名密钥使用平台加密设施存储。

出站 body 为 Event envelope，`data` 只包含 `export` 指定字段。签名头保持 `X-Cowork-Event-ID`、`X-Cowork-Timestamp`、`X-Cowork-Signature`，签名为 `HMAC-SHA256(secret, timestamp + "." + rawBody)`。同一投递的事件 ID 和正文固定，接收端按事件 ID 去重；网络超时和回执丢失可能导致重复接收。

HTTP 2xx 成功；网络失败、429、5xx 独立重试；其余非 2xx 结束为 dead。最多 9 次尝试，失败间隔依次为 10 秒、30 秒、2 分钟、10 分钟、30 分钟、2 小时、6 小时、12 小时。管理员或有工作区写权限的成员可通过现有投递重试接口给 dead 记录追加 9 次预算。重试保存累计次数和诊断，不重新执行 DAG。

目标必须为 HTTPS；投递器验证 DNS 解析的全部地址并固定连接已验证 IP，禁止重定向和访问回环、链路本地或未授权私网地址。新的业务连接不提供私网例外配置。试运行不发送结果通知。

## Hub 节点执行

节点的作者配置只有 `agentRef`、`task` 和任务编排字段。`agentRef` 包含 `assetId`、`releaseId`、`version`、`digest`；发布、准入、派发、恢复及每次节点调用前按相同 Hub 发布复核当前授权。节点分配使用 `POST /api/v1/cowork/node-assign`，以 `Idempotency-Key` 和 `expectedRevision` 原子保存绑定及回执，不创建 Employee。

Hub 发布必须明确提供 `agentBotOptions` 中的模型和 `runtimeId`。控制面解析角色指令、模型、CLI 和能力摘要，角色指令不参与任务模板渲染。模型凭据始终取流程所属 Workspace；缺失冻结绑定时拒绝执行，不使用个人密钥或回补旧运行数据。

Run 保存发布时的 `runAs`，触发者单独记录为 `createdBy`。Worker 每个节点和每次重试前调用内部授权入口；短期凭据绑定 Run、冻结摘要与执行代次，不写入 journal、不传给 Agent CLI。恢复中的新代次必须对应已保存的恢复命令。默认授权入口使用控制面内网 Service；跨网络部署可通过 `FUSION_AUTOMATION_AUTHORIZATION_URL` 配置。它独立于包下载 CDN 地址。已开始的外部调用无法因后续撤权回滚。

本次后端合同不再接受 Employee、内嵌执行参数及旧节点能力字段；旧 schema、旧运行 ID、缺失环境快照或模型绑定不能通过兼容路径继续执行。前端页面本阶段暂缓，需按新的作者合同接入。

本次后端的形式模型与生产代码验证对应见 [Hub 与共享通知验证](../../control-plane/docs/verification/automation-hub-notifications/README.md)。

## 验证与后续

已通过真实 PostgreSQL race 测试：重复接收、不同载荷冲突、多订阅分发、多消费者、手动与外部串行、停用/权限撤销、终态事件唯一性、循环深度限制、签名与租户伪造、回调重试不重跑、错误导出不阻塞。88 个相关前端/共享控件测试、TypeScript、生产构建通过；Chrome 的 390/768/1024/1440 无页面横向溢出，验证了标签键盘操作和结果投递控件。预览使用隔离夹具，未写业务数据。

已完成 Chrome 页面创建 → Webhook / Kubernetes CronJob → 真实 APIGO Luna → 签名 HTTPS 回调验收，记录见 [浏览器 E2E 报告](automation-browser-e2e-20260909.md)。验收接收端确认 HTTP 204；外部业务系统后续处理确认仍需业务方接入。生产需配置独立 Workspace Runner、模型/能力、来源与目标。

后续扩展：订阅编辑/停用与可视化定时管理、队列容量/保留期策略、可配置并发与截止时间、失败事件重放 UI、业务确认事件、受控分支/审批、节点续跑。现有业务数据和旧发布 digest 不重写。
