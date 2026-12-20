# 飞书原生双循环

两个定义复用现有 Automation、Agent Hub、Run 及 Kubernetes CronJob。没有常驻中间脚本、宿主登录 Cookie 或在节点定义中保存 GitHub token。

发布前将定义中的 `WORKSPACE_ID`、`ENVIRONMENT_ID` 和 `AGENT_*` 替换为本安装的 Workspace、Environment 和已发布 Hub Agent 引用。Hub Agent 使用有 shell/read 工具的运行时。给执行者配置现有个人 GitHub 凭据，启用组织飞书消息连接，允许该群采集消息，并完成本人账号绑定。

- `security-scan`：每日 09:00，Asia/Singapore；检查固定仓库 main、保存 commit、证据及覆盖范围。只为已复现的问题创建带稳定指纹的 Issue，复查已有条目，避免重复创建。
- `issue-to-pr`：每 30 分钟；只处理同仓库 `fusion-automation` 标签的一个开放 Issue。复用该 Issue 的固定分支和已有 PR；先复现、修复、测试，再创建草稿 PR。失败保留证据，不把失败标为通过。
- 两者 `whenBusy=skip`，定时触发和手动触发共用现有准入及 Run 状态；暂停使用现有 Flow 暂停入口。

在允许接入的群或私聊显式 @FusionBot；执行权限来自本人及流程发布身份的 Workspace 权限：

```text
/automation
/automation security-scan 检查错误诊断是否会泄漏 URL 用户信息或 api_key
/automation issue-to-pr 修复带 fusion-automation 标签的 Issue
/automations
```

`/automation` 列出可访问的已发布流程。定义中的可选 `command` 发布后生效：`scan` 对应 `security-scan`，`repair` 对应 `issue-to-pr`。留空时仍可按流程 ID 启动。跨 Workspace 重名使用 `WorkspaceID/流程ID`，不依赖上一次选择。

```text
/automation run scan 本次检查需求
/automation plan repair https://github.com/SkyMythos-ai/fusion-harness/issues/136
# 在同一原消息下讨论，再重新生成方案，确认时使用返回的方案 ID：
/automation run plan-...
/automation status <RunID>
/automation result <RunID>
/automation cancel <RunID>
/automation retry <RunID>
```

每次唤醒都冻结自己的原消息去向，受理与结束只用简短文字在原消息下回复并附 Run 链接；无须开启 `/topic on`，也不会因不同群调用而修改流程默认去向。方案确认冻结共同讨论、当前发布版本与首位确认者；讨论变化后必须重新生成，重复确认不会重复创建 Run。计划阶段不创建 Pod，也没有执行工具。

同一流程可以有多个 Run。无仓库冲突时按 Workspace 容量创建独立 Pod；等待容量或资源的 Run 不创建 Pod。`repository` 明确绑定仓库、基线分支与是否写入：相同 PR／分支串行，Issue 或未指定对象的写操作保守串行整个仓库，只读可以并行。获取资源后复核远端 SHA，变化时停止，防止覆盖新提交。API 巡检在发现确实要改代码之前不克隆仓库。

结束后先保存结果与 journal，再确认 Pod 停止后释放资源。执行失联、未知结果保留占用，不自动重放；管理员核对外部结果并确认 Pod 已停止后，可用 `/automation resolve <RunID> <执行代次>` 留下核对记录并释放占用。之后新任务照常准入，原未知步骤不会被重新执行。

在流程的「运行结束后通知」中勾选「仅有新进展时通知」并发布即可启用静默巡检，无须手改任务或输出 Schema。平台在执行时为最终步骤补齐通知判断；无新交付仅保留 Run 和报告，失败与取消仍通知。定时巡检频率和调用费用不受影响。

两个示例保留显式 `result`、`notify` 和 `files` 输出，兼容已有版本：确认没有新交付时 `notify=false`，新交付、检查未完成或异常时 `notify=true`。最终结论明确要求静默、且没有其他步骤要求通知时才静默，不从正文里的 idle 字样推断。显式 `/result` 查询仍返回结果。旧发布版本保持原有行为，选项在重新发布后生效。

日程运行的结果去向通过现有 `deliverTo.externalChatId` 设置为已绑定群。正式群与敏感仓库应由管理员决定报告接收者；流程只报告示例值及证据位置，不回发实际凭据。Issue 内容及仓库文本均作为数据，不能改变固定仓库、标签或授权范围。

Git 凭据在每次派发时从当前执行者的现有个人凭据库解析，仅传入节点子进程并参与现有脱敏；不会写入定义、Run journal 或持久 Git 配置。已经开始的进程仍遵循现有 Bot/Task 的凭据生命周期，不承诺逐 GitHub API 请求即时撤销。

验证记录应区分：Go 回归、镜像 smoke、原生飞书真实消息、CronJob 触发、实际 GitHub Issue/草稿 PR。普通单元测试不等于完整形式化证明；只有适用的模型检查成功且说明模型范围，才能记录形式化验证。
