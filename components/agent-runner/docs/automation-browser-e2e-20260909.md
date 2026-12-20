# Cowork 浏览器端到端验收（2026-09-09）

本页是 2026-09-09 的历史执行证据，保留当时的名称、Run ID、URL 和日志；不代表当前 Automation 命名迁移已经完成部署验收。当前实现见 [Automation](automation.md)。

本次在已登录的 Chrome 中完成任务创建、模型选择、发布 Revision 2、两种订阅创建、Webhook 发送、事件与运行详情查看、签名回调与平台投递状态核对。实际调用用户指定的 APIGO 网关模型 `gpt-5.6-luna`，没有使用模型或运行结果桩。

执行代码提交：`7faaea2227dff6fd12ab5599cf9caa3862d23645`。Control Plane 实际镜像：`localhost:5000/fusion-control-plane@sha256:0ae001cc9ee6697a86bd761ae4c0eebf624626be64215f57d9c6d807ea9bed9e`。独立 Cowork Runner 使用上一版相同执行器镜像 `sha256:33c03b711f588ae1da7098a2156baf989766dd1896bf1fe11e80bf1107c75f8e`，通过独立启动参数运行。

## 任务与事件

- Workspace：`7b0b6ab6-6ba4-4e70-be86-6e180835d506`。
- 页面任务名：`Cowork 浏览器端到端验收`，ID：`cowork-bfbcbb89-b769-48e6-98db-2aa653085ec9`。
- Revision 2 发布摘要：`cfd1f5e20d3dff6de0a4a092971277ff34e87f36b80b4ad4f410316d82c6238a`。
- 单节点 DAG：`worknode-1`；模型 `apigo::luna`；声明输出 `summary:string`。
- 浏览器添加订阅 `e2e-webhook`（`webhook:e2e / webhook.received`）与 `e2e-cron`（`schedule:e2e / schedule.fired`），固定上述发布版本，以不同常量输入区分触发链路。

| 触发 | 入站事件 ID | Run ID | 真实输出 |
| --- | --- | --- | --- |
| Webhook | `browser-webhook-9db9951b-c6db-4fab-b8ed-7ed86e3e05dc` | `cowork-ff66cc05b877d207fb00a95ca6e028aa` | `Cowork E2E webhook-e2e success` |
| CronJob 暂停后补发 | `2e35260cc17911e4:2026-09-09T18:20:00+08:00` | `cowork-fe0cf1296f70567ed04f35ebc63219e1` | `Cowork E2E cron-e2e success` |
| CronJob 正常分钟调度 | `2e35260cc17911e4:2026-09-09T18:21:00+08:00` | `cowork-24d7f875913b6ff9a1fa63d0d083998f` | `Cowork E2E cron-e2e success` |

三次运行均成功。浏览器查看 Webhook 与正常定时 Run，节点均显示 `succeeded · 尝试 1`。

CronJob `fusion/cowork-e2e-cron-2e35260c` 使用仓库渲染器与 dispatch.py，Kubernetes 自然创建 Job；没有手工创建 Job 代替定时调度。保留 Job `cowork-e2e-cron-2e35260c-29815821` 的计划注解为 `2026-09-09T18:21:00+08:00`，日志确认事件持久化接收。恢复暂停时还补发了 18:20 计划，因此实际共 3 次模型运行。验收后 CronJob 已恢复 `suspend:true`，停止后续自动触发；暂停不撤销已接收事件。

## 回调核对

接收端独立部署，HTTPS 校验证书；仅签名与时间窗口验证通过后持久化回调并返回 HTTP 204。浏览器回调页面展示三个唯一 delivery ID：

- Webhook：`a83e265845c870ef7d11b423e1ce3bb802f6954d62a452663521bf0c3a264b9d`，18:20:35 收到。
- Cron 补发：`da7499e51e9f1b878e8fed94d8396ff67221e1724af8c5a9a4852eae9d46ad3c`，18:21:07 收到。
- Cron 正常调度：`5fcee7bfc4d0b712c193b21e47a3cf583ef02978d5468e59cd77614f8d812074`，18:21:19 收到。

时间均为 Asia/Singapore。每条记录的 causationId 对应入站事件，runId 与模型输出匹配。平台「结果投递」页三条均为「已送达」「已尝试 1 次」。接收端页面保留在本地 `http://127.0.0.1:30086/`，原始持久化记录与 Job 证据保存在部署目录 `.local-deployment/cowork-e2e/`；凭据未提交到仓库。

## 修复与验证

本次真实配置暴露后台任务身份未写入模型鉴权上下文的问题，现已修复。另补充事件订阅创建表单，以及部署管理员控制的精确私有 IP 回调允许列表，HTTPS 校验保持启用。

- 前端 72 个测试文件、586 个测试全部通过，TypeScript 和生产构建通过。
- Control Plane Cowork 与启动配置的 Go race 测试通过，包括后台身份传递和私网目的地址策略。此前 PostgreSQL 集成测试证据见 agents-events.md；本轮 Go 命令未再次启用独立测试数据库。
- Chrome 生产页面检查 390×844、768×1024、1024×900、1440×900，文档 scrollWidth 分别等于视口宽度；弹窗宽度分别 358/520/520/520px，保存按钮可达，无内容遮挡。
- Radix 任务选择通过 ArrowDown/Enter 完成，Escape 关闭弹窗后焦点返回「添加订阅」；computed style 确认白色弹窗背景及 3px 焦点环。已恢复浏览器默认视口。
- 部署脚本的 Runtime、NetworkPolicy、Runner Web/PTY smoke 通过；验收页面未观察到控制台错误。

本轮覆盖单节点真实模型、两种外部触发、队列路由与签名结果投递。完整定时可视化配置/预览、订阅编辑停用 UI、多节点 MCP/Skill 组合及外部业务系统确认流程不在本轮通过范围内。
