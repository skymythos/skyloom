# 全路由剩余业务验收

`route-public-browser.mjs` 使用真实本地站点和全新匿名浏览器上下文。匿名登录保护、`next` 保留及公开失败恢复不等于登录后的业务验收。`route-contract.test.tsx` 使用真实 App/OnboardingGate，但目标业务页使用替身。`route-matrix.json` 的组件断言是另一证据层。

## 登录已完成后的剩余边界

1. 用户已在右侧正常登录。根代理通过已有浏览器页面验收；不读取或复制 cookie。登录不再是阻塞。当前部署未证明包含 main 新代码，现有部署业务证据与 main 组件/路由测试分别记录。
2. 在已有工作区中选一个可使用测试资产的 workspace；所有业务请求、导航参数和资源归属必须指向该 workspace。另一无权限 workspace 用于拒绝/隔离验收，不能以切换网址仍有页面标题判成功。
3. 逐路由主动作后检查真实响应、刷新后的持久状态及错误反馈。动态详情路由必须使用当前真实列表返回的 ID；`route-fixture` 等匿名测试 ID 仅用于登录保护。

|业务类别|最小业务动作与结果|额外配置/数据|
|---|---|---|
|账号与入门|更新一个可恢复的偏好，刷新确认；返回原设置；未完成入门保留目标路径|正常登录账号；入门状态|
|工作区设置/平台配置|核对当前权限；管理员保存可恢复的非敏感字段；只读成员无写入口且接口拒绝|成员与管理员角色；避免更换生产连接配置|
|MyAI/员工/市场资产|从列表选真实资产，查看归属/版本，发起员工协作后确认会话的employeeId与workspace|可用员工/市场资产；实际模型用于回复验收|
|主会话/群聊/Thread|发送测试消息，收到持久消息；打开Thread保持草稿；刷新恢复；失败后可重试|模型凭据、可用Sandbox；群聊成员|
|任务/执行/观测|创建可控任务，追踪Run/WorkNode，审批/取消后刷新确认终态；上下文tab指向同一Run|可执行环境与模型；已有Run/WorkNode|
|Flow/Automations|保存草稿，刷新确认revision；发布/试运行，确认真实Run；失败保存保留草稿|可执行环境、模型、通知目标（按Flow需要）|
|知识库|选择真实base，上传无敏感测试文档，查询命中来源；删除后确认不再召回|知识服务与索引处理完成|
|连接器/MCP/通知/企业IM|打开真实连接，测试明确失败与成功；禁用后能力隐藏；回滚原配置|用户授权的测试连接与渠道，凭据由用户配置|
|开发环境/工作空间|启动测试环境，文件创建/重开持久；停止后状态正确；权限失败不暴露其他workspace文件|可用Sandbox/PDE后端及配额|
|旧路由/布局组|登录后逐旧路径进入规范页面，核对workspace/资源ID/tab；不计独立业务页|对应业务页真实资源|

## 可复用浏览器夹具的边界

- `page-slices-browser.mjs`：市场搜索/筛选/分页、工作区表单校验与脏状态；API夹具，写接口被拒绝，不能证明真实保存。
- `workspace-chat-browser.mjs`：真实会话组件的隔离交互；不能证明真实模型或持久化。
- `skybot-environment-gate-browser.mjs`：环境阻断与草稿保留；不能证明Sandbox启动成功。
- `g1-tool-browser.mjs` / `g2-tool-browser.mjs`：工具卡及消息组件探针，不覆盖全部路由业务。
- `overlay-matrix-browser.mjs` / `control-gallery-browser.mjs`：共享控件与浮层，不覆盖页面业务。

禁止为覆盖数字对任意未知接口统一返回空成功。新增页面fixture必须列出明确operation、请求作用域与响应结构，未知接口立即失败。

## 逐项录入真实业务证据

使用 `route-business-evidence-template.json` 的顶层结构，每个 action 包含 `id`、manifest 中精确 `route`、真实 `actualPath`、`action`、`expected`、`observed`、`status`（passed/blocked/failed/observed）、`scope`、`performedAt`、`evidenceReference` 和 `sourceRevisionVerified: false`。不保存凭据、cookie 或完整消息敏感内容。

由根代理确认记录后运行 `node fixtures/tdesign-migration/route-business-evidence.mjs <evidence.json>`，输出独立 `deployed-business-evidence.json`。helper 不改 route-matrix，不从一个动作推导整个路由或相邻路由通过。

当前剩余边界是实际资源、模型/Agent/Sandbox/连接配置、角色与失败分支，以及尚未部署的新链路。已验证动作由根代理最终逐项提供；例如缺 Agent 导致发布拦截是阻断分支证据，不能记为发布成功。
