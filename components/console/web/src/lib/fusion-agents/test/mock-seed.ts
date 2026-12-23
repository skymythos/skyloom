// 示例数据：只用于界面验证，不代表真实环境或运行。
import type { ConnectorEventCatalog } from "../../../api/generated/models";
import type { ConnectorEventField } from "../../../api/generated/models";
import type { Capability, EventConnector, EventTrigger, FlowDefinition, FlowStep, ModelChoice, RunDetail, RunEnvironment, WaitItem } from "../contract";
import { newStep as emptyStep } from "../flow-rules";
import { newSchedule } from "../schedule";

/** slug 相当于应用市场资产 ID；name 是显示名称，默认等于 slug。 */
const cap = (kind: Capability["kind"], slug: string, version: string, extra: Partial<Capability> = {}): Capability =>
  ({ id: `${kind}/${slug}@${version}`, ref: `${kind}/${slug}@${version}`, kind, name: slug, version, ...extra });
const tpl = (platformKeys: string[] = [], ownKeys: string[] = []) => ({ template: { platformKeys, ownKeys } });

export const SEED_CAPABILITIES: Capability[] = [
  cap("skill", "release-check", "1.2.0", tpl([], ["DEPLOY_NAMESPACE"])),
  cap("skill", "repro-bug", "1.2.0"),
  cap("skill", "write-tests", "0.9.1"),
  cap("skill", "summarize", "0.3.0", { name: "summarize-report" }),
  cap("mcp", "monitor", "2.3.0", { name: "监控 MCP", plaintextCredential: true, ...tpl([], ["URL", "TOKEN"]) }),
  cap("mcp", "github", "1.4.0", { name: "GitHub MCP", ...tpl(["GITHUB_TOKEN"]) }),
  cap("cli", "gh", "2.62.0", { platform: "any" }),
  cap("cli", "jq", "1.7.1", { platform: "any" }),
  cap("cli", "kubectl", "1.31.2", { platform: "linux/amd64" }),
  cap("cli", "go", "1.24.3", { platform: "linux/amd64" }),
];

/** 应用市场里已发布、但还没有加入任何环境的能力。 */
export const SEED_MARKET_ONLY: Capability[] = [
  cap("skill", "code-review", "1.0.0"),
  cap("skill", "code-review", "1.1.0"),
  cap("cli", "rg", "14.1.0", { platform: "any" }),
  cap("mcp", "internal-wiki", "0.4.0", { plaintextCredential: true }),
];


export const SEED_IM_GROUPS = [{ chatId: "oc_release", name: "发布群" }, { chatId: "oc_dev", name: "研发群" }];
export const SEED_MEMBERS = ["林舟", "周岚", "陈默", "许宁"];

const asset = (capabilityId: string, keys: string[], updatedAt: string) => keys.map((key) => ({ capabilityId, key, updatedAt }));

/** usedBy 由 mock-api 按编排计算，这里留空。 */
export const SEED_ENVIRONMENTS: RunEnvironment[] = [
  {
    id: "dev", workspaceId: "core-platform", scope: "workspace", name: "开发", description: "开发集群与测试仓库。可以写。", revision: 7, usedBy: [],
    values: [{ key: "GITHUB_TOKEN", updatedAt: "09-28" }, { key: "KUBECONFIG", updatedAt: "09-12" }],
    assetValues: [...asset("mcp/monitor@2.3.0", ["URL", "TOKEN"], "09-28"), ...asset("skill/release-check@1.2.0", ["DEPLOY_NAMESPACE"], "09-20")],
  },
  {
    id: "test", workspaceId: "core-platform", scope: "workspace", name: "测试", description: "预发集群。数据每晚重置。", revision: 2, usedBy: [],
    values: [{ key: "GITHUB_TOKEN", updatedAt: "10-01" }],
    assetValues: asset("mcp/monitor@2.3.0", ["URL", "TOKEN"], "10-01"),
  },
  {
    id: "prod", workspaceId: "core-platform", scope: "workspace", name: "生产", description: "生产集群。令牌只读，重启需要 KUBECONFIG。", revision: 3, usedBy: [],
    values: [{ key: "KUBECONFIG", updatedAt: "10-02" }],
    assetValues: [...asset("mcp/monitor@2.3.0", ["URL", "TOKEN"], "10-02"), ...asset("skill/release-check@1.2.0", ["DEPLOY_NAMESPACE"], "10-02")],
  },
];

export const SEED_MODELS: ModelChoice[] = [
  { key: "gw-main::claude-sonnet-5-5", label: "claude-sonnet-5-5" },
  { key: "gw-main::claude-opus-5-5", label: "claude-opus-5-5" },
  { key: "gw-fast::claude-haiku-4-5", label: "claude-haiku-4-5" },
];

/** 示例步骤默认使用第一个示例模型。 */
export function newStep(id: string, name: string, patch: Partial<FlowStep> = {}): FlowStep {
  return emptyStep(id, name, { agentRef: { assetId: `hub-${id}`, releaseId: `release-${id}`, version: "1.0.0", digest: "a".repeat(64) }, agentName: "工程师", runtime: "claude", model: SEED_MODELS[0].key, ...patch });
}

const base = { notifications: [], workspaceId: "core-platform", deliverTo: null, policy: { budgetUsd: 3, timeoutMinutes: 20, whenBusy: "skip" as const } };
const task = (name: string) => ({ name, type: "string" as const, required: true, source: `task:${name}` });

export const SEED_FLOWS: FlowDefinition[] = [
  {
    ...base, id: "daily-release", name: "每日发布巡检", mode: "single", environmentId: "prod",
    steps: [newStep("inspect", "巡检", { task: "检查昨晚的生产发布和告警。能自愈的记录结论，不能自愈的给出建议。\n范围：{{text}}", capabilities: ["skill/release-check@1.2.0", "mcp/monitor@2.3.0", "cli/kubectl@1.31.2"], inputs: [task("text")], environment: [{ name: "KUBECONFIG", valueFromEnvironment: "KUBECONFIG" }], })],
    trigger: { ...newSchedule("Asia/Shanghai"), time: "09:00" }, deliverTo: "oc_release",
    state: "active", changed: true, draftRevision: 4, publishedRevision: 3, updatedAt: "10-05 18:20",
  },
  {
    ...base, id: "issue-triage", name: "新 Issue 分诊", mode: "multi", environmentId: "dev",
    steps: [
      newStep("triage", "分诊", { task: "判断 issue 类型，能复现就写出复现步骤。\nIssue：{{text}}", capabilities: ["skill/repro-bug@1.2.0", "mcp/github@1.4.0"], inputs: [task("text")], position: { x: 40, y: 80 } }),
      newStep("fix", "修复", { task: "根据复现步骤修复问题，并补充测试。\n复现：{{分诊}}", capabilities: ["skill/write-tests@0.9.1", "cli/go@1.24.3"], inputs: [{ name: "triage", type: "string", required: true, source: "worknode:triage:result" }], environment: [{ name: "GITHUB_TOKEN", valueFromEnvironment: "GITHUB_TOKEN" }], dependsOn: ["triage"], position: { x: 320, y: 20 } }),
      newStep("note", "回复", { task: "在 issue 下回复处理结论。\n复现：{{分诊}}\n修复：{{修复}}", capabilities: ["mcp/github@1.4.0"], inputs: [{ name: "triage", type: "string", required: true, source: "worknode:triage:result" }, { name: "fix", type: "string", required: true, source: "worknode:fix:result" }], dependsOn: ["triage", "fix"], position: { x: 600, y: 80 } }),
    ],
    trigger: { kind: "webhook" },
    policy: { ...base.policy, whenBusy: "queue" },
    state: "active", changed: false, draftRevision: 5, publishedRevision: 5, updatedAt: "10-04 11:02",
  },
  {
    ...base, id: "nightly-cost", name: "夜间成本巡检", mode: "single", environmentId: "prod",
    steps: [newStep("cost", "巡检", { task: "统计昨晚各集群的资源用量，找出空闲超过 6 小时的实例。", capabilities: ["mcp/monitor@2.3.0", "skill/summarize@0.3.0"], inputs: [] })],
    trigger: { ...newSchedule("Asia/Shanghai"), frequency: "weekdays", time: "07:30", cron: "30 7 * * 1-5" }, deliverTo: "oc_dev",
    state: "active", changed: false, draftRevision: 2, publishedRevision: 2, updatedAt: "10-06 08:12",
  },
  {
    ...base, id: "weekly", name: "周报汇总", mode: "single", environmentId: "dev",
    steps: [newStep("sum", "汇总", { task: "汇总本周的发布、故障和成本，写成周报。", capabilities: ["skill/summarize@0.3.0"], inputs: [] })],
    trigger: { kind: "manual" }, state: "draft", changed: false, draftRevision: 1, publishedRevision: null, updatedAt: "10-03 09:40",
  },
  {
    ...base, id: "alert-fix", name: "告警定位与修复", mode: "multi", environmentId: "dev",
    steps: [
      newStep("locate", "定位", { task: "根据告警找出根因。只读，不做修改。\n告警：{{alert}}", capabilities: ["mcp/monitor@2.3.0"], inputs: [task("alert")], environmentId: "prod", position: { x: 40, y: 60 } }),
      newStep("repair", "修复", { task: "按根因修复代码，并补充测试。\n根因：{{定位}}", capabilities: ["skill/write-tests@0.9.1", "cli/go@1.24.3"], inputs: [{ name: "locate", type: "string", required: true, source: "worknode:locate:result" }], environment: [{ name: "GITHUB_TOKEN", valueFromEnvironment: "GITHUB_TOKEN" }], dependsOn: ["locate"], position: { x: 320, y: 60 } }),
    ],
    trigger: { kind: "manual" }, state: "draft", changed: false, draftRevision: 1, publishedRevision: null, updatedAt: "10-06 10:15",
  },
];

export const SEED_RUNS: RunDetail[] = [
  {
    id: "r-1006a", flowId: "daily-release", flowName: "每日发布巡检", revision: 3, environmentId: "prod", source: "定时", trial: false, status: "waiting",
    conclusion: "等待回答：确认异常 Pod 的排查范围", deliverTo: "oc_release",
    inputs: { text: "昨晚 22:00 至今早 08:00" }, effects: [], artifacts: [], createdAt: "今天 09:00",
    events: [{ at: "09:00:02", text: "运行开始" }, { at: "09:03:40", text: "请求写操作：kubectl rollout restart", tone: "warn" }, { at: "09:03:41", text: "已保存进度，等待回答", tone: "info" }],
    steps: [], flowSteps: [], environments: [], models: [], usage: null, activeMillis: 0, budgetUsd: 0, delivery: null, triggerSource: { kind: "schedule" },
  },
  {
    id: "r-1005a", flowId: "daily-release", flowName: "每日发布巡检", revision: 3, environmentId: "prod", source: "定时", trial: false, status: "succeeded",
    conclusion: "昨晚 3 次发布全部完成，1 个告警已自愈", deliverTo: "oc_release",
    inputs: { text: "昨晚 22:00 至今早 08:00" }, effects: [{ operation: "发送消息", target: "发布群", status: "delivered", receipt: "om_8c1f", attachments: ["release-report-1005.md"] }], createdAt: "昨天 09:00",
    artifacts: [{ stepId: "inspect", stepName: "巡检", file: { uri: "s3://fusion-artifacts/core-platform/runs/r-1005a/inspect/release-report-1005.md", name: "release-report-1005.md", mediaType: "text/markdown", sizeBytes: 18432, sha256: "9f2c4e1a7b3d5f60c8e2a4b6d1f3e5a7c9b0d2e4f6a8c1e3b5d7f9a0c2e4b6d8" } }],
    events: [{ at: "09:00:02", text: "运行开始" }, { at: "09:02:41", text: "执行机器被回收，从上次进度继续", tone: "info" }, { at: "09:06:12", text: "结果已发送", tone: "ok" }],
    steps: [], flowSteps: [], environments: [], models: [], usage: null, activeMillis: 0, budgetUsd: 0,
    delivery: { status: "sent", attempts: 1, updatedAt: "2026-10-06T09:06:12Z" }, triggerSource: { kind: "schedule" },
  },
  {
    id: "r-1004c", flowId: "issue-triage", flowName: "新 Issue 分诊", revision: 5, environmentId: "dev", source: "GitHub 事件", trial: false, status: "failed",
    conclusion: "没有可执行的复现步骤", deliverTo: null,
    inputs: { text: "#4809 支付回调偶发超时" }, effects: [], artifacts: [], createdAt: "10-04 15:12",
    events: [{ at: "15:12:09", text: "运行开始" }, { at: "15:20:31", text: "“分诊”执行失败", tone: "error" }],
    steps: [], flowSteps: [], environments: [], models: [], usage: null, activeMillis: 0, budgetUsd: 0, delivery: null, triggerSource: { kind: "event" },
  },
];

export const SEED_WAITS: WaitItem[] = [
  { id: "w-1", kind: "question", flowId: "daily-release", runId: "r-1006a", flowName: "每日发布巡检", stepName: "巡检", title: "需要排查 payment-gateway 的哪些 Pod？", approvers: ["林舟", "周岚"], operation: "kubectl rollout restart deploy/payment-gateway", createdAt: "23 分钟前" },
];

/** 事件触发可选的 Connector（示例）：GitHub git connector 与 Linear/Jira tracker connector。 */
export const SEED_EVENT_CONNECTORS: EventConnector[] = [
  { id: "github-com", name: "GitHub", provider: "github", ready: true },
  { id: "github-enterprise", name: "GitHub Enterprise", provider: "github", ready: true },
  { id: "linear-com", name: "Linear Workspace", provider: "linear", ready: true },
  { id: "jira-site", name: "Jira Site", provider: "jira", ready: true },
];

const eventField = (name: string, type: ConnectorEventField["type"], description = ""): ConnectorEventField => ({ name, type, description });

/** Linear 事件的通用字段。 */
const linearFields = (...extra: ConnectorEventField[]): ConnectorEventField[] => [
  eventField("action", "string", "Linear action"), eventField("resource", "string", "实体类型"), eventField("actor", "string", "执行变更的用户"), eventField("url", "string", "实体 URL"), ...extra,
];
/** Jira 事件的通用字段。 */
const jiraFields = (...extra: ConnectorEventField[]): ConnectorEventField[] => [
  eventField("webhook_event", "string", "Jira webhookEvent"), eventField("issue_key", "string", "Issue key"), eventField("project_key", "string", "项目 key"), eventField("user", "string", "触发用户"), ...extra,
];

/** 示例目录：每个 family 少量精确事件类型，字段与服务端目录同名。 */
export const SEED_CONNECTOR_EVENT_CATALOG: ConnectorEventCatalog = {
  providers: [{
    provider: "github",
    events: [
      { type: "github.push", description: "向仓库推送分支或标签。", fields: [eventField("repository", "string", "仓库 full_name"), eventField("ref", "string", "完整引用名"), eventField("branch", "string", "分支名"), eventField("commit_count", "number", "提交数")] },
      { type: "github.pull_request.opened", description: "打开 Pull request。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("number", "number", "Pull request 编号"), eventField("title", "string", "标题"), eventField("author", "string", "作者 login"), eventField("body", "string", "正文")] },
      { type: "github.pull_request.closed", description: "关闭 Pull request。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("number", "number", "Pull request 编号"), eventField("title", "string", "标题"), eventField("author", "string", "作者 login")] },
      { type: "github.issues.opened", description: "打开 Issue。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("number", "number", "Issue 编号"), eventField("title", "string", "标题"), eventField("author", "string", "作者 login")] },
      { type: "github.issues.closed", description: "关闭 Issue。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("number", "number", "Issue 编号"), eventField("title", "string", "标题")] },
      { type: "github.issue_comment.created", description: "创建 Issue 或 Pull request 评论。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("number", "number", "所属编号"), eventField("comment_body", "string", "评论正文"), eventField("author", "string", "评论作者")] },
      { type: "github.workflow_run.completed", description: "GitHub Actions 工作流运行完成。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("workflow_name", "string", "工作流名称"), eventField("conclusion", "string", "运行结论")] },
      { type: "github.release.published", description: "发布 Release。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("tag_name", "string", "标签名"), eventField("name", "string", "Release 名称")] },
      { type: "github.pull_request_review.submitted", description: "提交 Pull request 评审。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("number", "number", "Pull request 编号"), eventField("state", "string", "评审结论"), eventField("review_body", "string", "评审正文")] },
      { type: "github.check_run.completed", description: "Check run 完成。", fields: [eventField("action", "string", "GitHub action"), eventField("repository", "string", "仓库 full_name"), eventField("check_name", "string", "Check run 名称"), eventField("conclusion", "string", "完成结论")] },
    ],
  }, {
    provider: "linear",
    events: [
      { type: "linear.issue.create", description: "创建 Linear Issue。", fields: linearFields(eventField("issue_identifier", "string", "Issue identifier"), eventField("issue_title", "string", "标题"), eventField("issue_state", "string", "工作流状态"), eventField("team", "string", "团队 key"), eventField("assignee", "string", "负责人")) },
      { type: "linear.issue.update", description: "更新 Linear Issue。", fields: linearFields(eventField("issue_identifier", "string", "Issue identifier"), eventField("issue_title", "string", "标题"), eventField("issue_state", "string", "工作流状态"), eventField("team", "string", "团队 key")) },
      { type: "linear.issue.remove", description: "删除 Linear Issue。", fields: linearFields(eventField("issue_identifier", "string", "Issue identifier"), eventField("issue_title", "string", "标题")) },
      { type: "linear.comment.create", description: "创建 Linear 评论。", fields: linearFields(eventField("issue_identifier", "string", "所属 Issue"), eventField("comment_body", "string", "评论正文")) },
      { type: "linear.project.create", description: "创建 Linear Project。", fields: linearFields(eventField("project_name", "string", "项目名称"), eventField("project_state", "string", "项目状态")) },
    ],
  }, {
    provider: "jira",
    events: [
      { type: "jira.issue_created", description: "创建 Jira Issue。", fields: jiraFields(eventField("issue_summary", "string", "Issue 标题"), eventField("issue_status", "string", "Issue 状态")) },
      { type: "jira.issue_updated", description: "更新 Jira Issue。", fields: jiraFields(eventField("issue_summary", "string", "Issue 标题"), eventField("issue_status", "string", "Issue 状态")) },
      { type: "jira.issue_deleted", description: "删除 Jira Issue。", fields: jiraFields() },
      { type: "jira.comment_created", description: "创建 Jira 评论。", fields: jiraFields(eventField("comment_body", "string", "评论正文")) },
      { type: "jira.worklog_updated", description: "更新 Jira 工作日志。", fields: jiraFields() },
    ],
  }],
};

/** 示例事件触发：GitHub Connector 收到打开的 Pull request 时运行。 */
export const SEED_EVENT_TRIGGER: EventTrigger = { kind: "event", connectorId: "github-com", eventTypes: ["github.pull_request.opened"], subject: "acme/widgets", mapping: {} };
