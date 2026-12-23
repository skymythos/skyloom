#!/usr/bin/env node
/**
 * 无后端多视口 Console 路由几何巡检脚本。
 * 托管 components/console/web/dist/ 并拦截 /api/v1/** 提供只读夹具，
 * 在 1024 / 1440 / 1920 桌面视口下巡检核心 Console 路由并输出结构化报告与截图。
 */
import { createServer } from "node:http";
import { existsSync } from "node:fs";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { evaluatePageLayout, resolveChromeExecutable, resolvePlaywrightCore } from "./layout-invariants.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "../..");
const WORKSPACE_ID = "fixture-workspace";
const STAMP = "2026-10-26T00:00:00Z";

const DEFAULT_ROUTES = [
  { name: "marketplace", path: `/w/${WORKSPACE_ID}/marketplace?type=mcp` },
  { name: "marketplace-skill", path: `/w/${WORKSPACE_ID}/marketplace?type=skill` },
  { name: "marketplace-flow", path: `/w/${WORKSPACE_ID}/marketplace?type=flow` },
  { name: "marketplace-worknode", path: `/w/${WORKSPACE_ID}/marketplace?type=worknode` },
  { name: "workspace-settings", path: `/w/${WORKSPACE_ID}/workspace-settings` },
  { name: "account-profile", path: "/account/profile" },
  { name: "account-preferences", path: "/account/preferences" },
  { name: "knowledge", path: `/w/${WORKSPACE_ID}/knowledge` },
  { name: "connectors", path: `/w/${WORKSPACE_ID}/connectors` },
  { name: "tasks", path: `/w/${WORKSPACE_ID}/tasks` },
  { name: "task-detail", path: `/w/${WORKSPACE_ID}/tasks/task-1?stage=deliver` },
  { name: "flows", path: `/w/${WORKSPACE_ID}/flows` },
  { name: "inbox", path: `/w/${WORKSPACE_ID}/inbox` },
  { name: "agents-flows", path: `/w/${WORKSPACE_ID}/agents/flows` },
  { name: "skybot-archived", path: `/w/${WORKSPACE_ID}/chat?mode=agent&view=archived` },
  { name: "development-environments", path: `/w/${WORKSPACE_ID}/development-environments` },
  { name: "development-environments-connector", path: `/w/${WORKSPACE_ID}/development-environments?tab=connector` },
  { name: "development-environments-extensions", path: `/w/${WORKSPACE_ID}/development-environments?tab=extensions` },
];

const MIME_TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".json": "application/json; charset=utf-8",
  ".woff2": "font/woff2",
};

function parseArgs(argv) {
  const opts = {
    distDir: path.join(repoRoot, "components/console/web/dist"),
    outDir: path.join(repoRoot, "output/verification/layout-patrol"),
    viewports: [1024, 1440, 1920],
    locales: ["zh-CN", "en"],
    assertLayout: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--dist") opts.distDir = path.resolve(argv[++i]);
    else if (arg === "--out") opts.outDir = path.resolve(argv[++i]);
    else if (arg === "--viewports") opts.viewports = argv[++i].split(",").map(Number);
    else if (arg === "--locales") opts.locales = argv[++i].split(",").filter(Boolean);
    else if (arg === "--assert-layout") opts.assertLayout = true;
  }
  return opts;
}

function buildUserFixtures() {
  const identity = {
    userId: "fixture-user",
    displayName: "Fixture User",
    email: "fixture@example.com",
    status: "active",
    isAdmin: false,
    isSystemAdmin: false,
    platformRole: "member",
    workspaceMemberships: [{ workspaceId: WORKSPACE_ID, workspaceName: "Fixture Workspace", workspacePublic: false, role: "workspace_admin" }],
    organizations: [],
    organizationMemberships: [],
  };
  const accountProfile = {
    userId: identity.userId,
    displayName: identity.displayName,
    title: "Staff Engineer",
    department: "Platform",
    employeeId: "E-1001",
    manager: "",
    timezone: "Asia/Shanghai",
    language: "zh-CN",
    theme: "light",
    taskNotifications: true,
    approvalNotifications: true,
    revision: 1,
    userRevision: 1,
    updatedAt: STAMP,
  };
  return {
    identity,
    accountProfile,
    onboarding: { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false },
    workspace: { id: WORKSPACE_ID, name: "Fixture Workspace", description: "布局巡检工作区", revision: 7, status: "active" },
  };
}

function makeAssetFixture(kind, scope, index) {
  const name = `fixture-${kind}-${index}`;
  const isTemplate = kind === "flow" || kind === "worknode";
  return {
    id: `${kind}-${scope}-${index}`,
    kind,
    scope,
    name,
    displayName: `${kind.toUpperCase()} Resource ${index}`,
    description: "Fixture catalog resource description for desktop viewport layout patrol verification.",
    authorUserId: scope === "public" ? "system" : "fixture-user",
    authorDisplayName: scope === "public" ? "系统" : "Fixture User",
    publisherKind: scope === "public" ? "system" : "user",
    latestVersion: "1.0.0",
    revision: 1,
    hasDraftChanges: false,
    maintenanceWorkspaceId: scope === "workspace" ? WORKSPACE_ID : "",
    createdAt: STAMP,
    updatedAt: STAMP,
    updatedBy: "Fixture User",
    releases: isTemplate
      ? [{
        version: "1.0.0",
        content: {
          kind: kind === "flow" ? "Flow" : "WorkNode",
          metadata: { name, title: `${kind.toUpperCase()} Resource ${index}` },
          spec: {
            title: `${kind.toUpperCase()} Resource ${index}`,
            description: "Fixture template description for card grid layout verification.",
            worknodes: kind === "flow" ? [{ id: "step-1", title: "Step 1", agentRuntime: "codex" }] : undefined,
          },
        },
      }]
      : [{ version: "1.0.0", content: { description: "Fixture capability asset description." } }],
  };
}

function buildFixtures() {
  const base = buildUserFixtures();
  const capabilities = [
    {
      ownerUserId: base.identity.userId,
      id: "fixture-skill-review",
      scope: "public",
      kind: "skill",
      name: "code-review",
      displayName: "代码审查",
      owner: "Fixture User",
      releases: [{ version: "1.0.0", sha256: "sha256:code-review", manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: "code-review", owner: "Fixture User", version: "1.0.0", raw: "" }, manifestSha256: "sha256:m", size: 2048, publishedAt: STAMP }],
      tags: { description: "按团队规范审查变更并给出分级问题清单。", categories: "代码生成,质量保障" },
      tagRevision: 1,
    },
  ];
  const marketplaceAssets = {
    mcp: [1, 2, 3, 4, 5].map((i) => makeAssetFixture("mcp", i <= 2 ? "workspace" : "public", i)),
    skill: [1, 2, 3, 4, 5].map((i) => makeAssetFixture("skill", i <= 2 ? "workspace" : "public", i)),
    flow: [1, 2, 3, 4, 5].map((i) => makeAssetFixture("flow", i <= 2 ? "workspace" : "public", i)),
    worknode: [1, 2, 3, 4, 5].map((i) => makeAssetFixture("worknode", i <= 2 ? "workspace" : "public", i)),
  };
  const kb = { id: "base-a", organizationId: "org-1", ownerWorkspaceId: WORKSPACE_ID, scope: "workspace", name: "产品与研发知识库", description: "保存需求与设计约定。", status: "active", revision: 1, createdBy: base.identity.userId, createdAt: STAMP, updatedAt: STAMP };
  const taskItem = { taskId: "task-1", id: "task-1", workspaceId: WORKSPACE_ID, title: "巡检任务示例", status: "completed", createdAt: STAMP, updatedAt: STAMP, createdBy: base.identity.userId, worknodes: [] };
  const taskSnapshot = {
    taskId: "task-1",
    workspaceId: WORKSPACE_ID,
    title: "E2E R5 Hybrid 5-Node DAG Run 2",
    flowId: "feature-delivery",
    flowVersion: "1.4.2",
    repository: "fusion/harness",
    baseBranch: "main",
    context: {
      objective: "Verify task detail header toolbar alignment and split workspace",
      revision: 1,
      frozenAt: STAMP,
      flowInputs: {},
      documents: [],
      workItems: [],
    },
    model: {
      gatewayId: "gateway",
      gatewayRevision: 1,
      profile: "coding",
      providerId: "openai",
      modelId: "gpt-5.1-mini",
    },
    mergeRequest: {
      provider: "github",
      branch: "fusion/task-1",
      url: "https://github.com/fusion/harness/pull/7",
      number: 7,
    },
    status: "failed",
    runtimeAvailable: false,
    executionGeneration: 2,
    runtimeGeneration: 1,
    creation: {
      runId: "run-1",
      status: "succeeded",
      phase: "done",
      attempt: 1,
      acceptedAt: STAMP,
      updatedAt: STAMP,
      completedAt: STAMP,
    },
    worknodes: [
      { id: "understand", title: "理解需求", status: "completed", dependsOn: [] },
      { id: "deliver", title: "整理交付", status: "failed", dependsOn: ["understand"], attempt: 1, codeRevision: "c4189e4678d71f48c98dc167934c987a29818d30" },
    ],
  };
  const flowDef = {
    scope: "workspace_private",
    workspaceId: WORKSPACE_ID,
    name: "release-check",
    releases: [{ version: "1.0.0", digest: "a".repeat(64), publishedAt: STAMP, notes: "", spec: { title: "发布检查流", description: "自动化发布验证流程", worknodes: [{ id: "verify", title: "Verify", agentRuntime: "codex" }] } }],
    tags: { latest: "1.0.0" },
    tagRevision: 1,
    updatedAt: STAMP,
    createdAt: STAMP,
  };
  const developmentEnvironment = {
    id: "d4da3f75ce6f59f2",
    ownerId: base.identity.userId,
    name: "LightMachine",
    size: "companion-slim",
    tier: "companion",
    imageTemplateId: "ubuntu-24.04",
    operatingSystem: "ubuntu",
    cpuMillis: 1000,
    memoryMiB: 2048,
    cpuLimitMillis: 1000,
    memoryLimitMiB: 2048,
    storageGiB: 10,
    pvcName: "dev-pvc-d4da3f75ce6f",
    storageClassName: "fusion-nfs",
    status: "running",
    desiredState: "running",
    ready: true,
    idleTimeoutMinutes: 30,
    lastActivityAt: STAMP,
    backupStatus: "disabled",
    legacyMigrationStatus: "not_applicable",
    createdAt: STAMP,
    updatedAt: STAMP,
    generation: 1,
    managedServices: [
      { id: "workspace-api", displayName: "Workspace API", port: 8081, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: STAMP } },
      { id: "terminal", displayName: "Web Terminal", port: 17681, protocol: "websocket", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: STAMP } },
    ],
  };
  const skybotCapabilities = {
    revision: 4,
    syncStatus: "synced",
    items: [
      { kind: "skill", id: "skill-codegraph", sourceType: "capability", name: "codegraph-navigator", displayName: "CodeGraph 代码导航", description: "自动建立本地代码语义图谱，支持跨模块实现定位与调用链追踪。", scope: "workspace", enabled: true, status: "ready", installedAt: STAMP, updatedAt: STAMP },
      { kind: "mcp", id: "mcp-github", sourceType: "asset", name: "github-enterprise", displayName: "GitHub Enterprise MCP", description: "读写企业代码仓库 Issue、Pull Request 与分支流水线检查状态。", scope: "workspace", enabled: true, status: "ready", installedAt: STAMP, updatedAt: STAMP },
      { kind: "mcp", id: "mcp-feishu", sourceType: "asset", name: "feishu-docs-mcp", displayName: "飞书文档与知识同步", description: "检索并同步个人有权限的飞书云文档、多维表格与知识库空间节点。", scope: "public", enabled: true, status: "auth_required", statusReason: "尚未绑定个人飞书账号，完成 OAuth 授权后自动下发访问凭据", installedAt: STAMP, updatedAt: STAMP },
    ],
  };
  return {
    ...base,
    capabilities,
    marketplaceAssets,
    kb,
    taskItem,
    taskSnapshot,
    flowDef,
    developmentEnvironment,
    skybotCapabilities,
    overview: { items: [], total: 0, counts: { completed: 0 }, succeeded: 0, failed: 0, successRate: 1, acceptedDeliveries: null, humanIntervention: null, asOf: STAMP, from: STAMP, to: STAMP, coverage: "task_only" },
  };
}

function buildApiTable(fx, search, locale = "zh-CN") {
  const kind = search.get("kind") || "mcp";
  const scope = search.get("scope") || "all";
  const archivedOnly = search.get("archived") === "true";
  const kindAssets = fx.marketplaceAssets[kind] ?? [];
  const filteredAssets = scope === "all" ? kindAssets : kindAssets.filter((asset) => asset.scope === scope);
  const archivedProjectsFixture = [
    {
      id: "proj-archived-1",
      userId: fx.identity.userId,
      workspaceId: WORKSPACE_ID,
      name: "LocalVerify-67654",
      mainConversationId: "conv-proj-1",
      rootPath: `/workspace/projects/${WORKSPACE_ID}/local-verify-67654`,
      instructions: "",
      revision: 3,
      archived: true,
      createdAt: STAMP,
      updatedAt: STAMP,
    },
  ];
  const archivedQuickChatsFixture = [
    {
      id: "qc-arch-1",
      userId: fx.identity.userId,
      workspaceId: WORKSPACE_ID,
      type: "agent_session",
      title: "你知道这个仓库是做什么的吗？",
      archived: true,
      lastMessagePreview: "SkyBot：这是一个融合 Console 前端与 Go 控制面的仓库。",
      createdAt: STAMP,
      updatedAt: STAMP,
    },
    {
      id: "qc-arch-2",
      userId: fx.identity.userId,
      workspaceId: WORKSPACE_ID,
      type: "agent_session",
      title: "你知道这个仓库是做什么的吗？",
      archived: true,
      lastMessagePreview: "SkyBot：一个测试临时目录，仅包含 README.md 文档。",
      createdAt: STAMP,
      updatedAt: STAMP,
    },
  ];
  return {
    "/api/v1/auth/me": { data: fx.identity },
    "/api/v1/account/profile-get": { data: { ...fx.accountProfile, language: locale } },
    "/api/v1/account/onboarding-get": { data: fx.onboarding },
    "/api/v1/account/onboarding-hidden-connectors": { data: { ids: [] } },
    "/api/v1/account/maas-get": { data: { state: "unavailable", canRetry: false } },
    "/api/v1/account/login-methods": { data: { passwordEnabled: true, providers: [] } },
    "/api/v1/workspace/get": { data: fx.workspace },
    "/api/v1/capability/list": { data: search.get("kind") === "skill" ? fx.capabilities : [] },
    "/api/v1/capability/skill-draft-list": { data: [] },
    "/api/v1/marketplace/asset-list": { data: filteredAssets },
    "/api/v1/git-connector/list-available": { data: [], total: 0 },
    "/api/v1/tracker-connectors/available": { data: [] },
    "/api/v1/tracker-connectors/credential-status": { data: [] },
    "/api/v1/user-git-credential/status": { data: [] },
    "/api/v1/user-llm-credential/status": { data: [] },
    "/api/v1/model/list-available": { data: [] },
    "/api/v1/chat/model/list-available": { data: { models: [] } },
    "/api/v1/chat/action-mode-get": { data: { requestedMode: "smart_approval", workspaceMaximum: { mode: "automatic", revision: 1 }, userDefault: { mode: "smart_approval", revision: 1 } } },
    "/api/v1/skybot/personal-model-keys/status": { data: [] },
    "/api/v1/enterprise-connector/connection-list": { data: [] },
    "/api/v1/governance/connector-list": { data: [] },
    "/api/v1/custom-connector/list": { data: [] },
    "/api/v1/custom-connector/status": { data: [] },
    "/api/v1/experience/resource-list": { data: [] },
    "/api/v1/development-environment/list": { data: [fx.developmentEnvironment] },
    "/api/v1/development-environment/upgrade-plan": { data: { environmentId: fx.developmentEnvironment.id, pvcName: fx.developmentEnvironment.pvcName, pvcUid: "uid-1", currentImage: "registry.example/dev:v2.14", targetImage: "registry.example/dev:v2.14", currentRevision: "1", targetRevision: "1", requiresStop: true, upgradeAvailable: false, upgradeInProgress: false } },
    "/api/v1/development-environment/resource-upgrade-plan": { data: { environmentId: fx.developmentEnvironment.id, currentSize: "companion-slim", currentCpuMillis: 1000, currentMemoryMiB: 2048, catalogRevision: 7, sizes: [{ id: "standard", name: "Standard", tier: "workstation", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: true, upgradeInProgress: false } },
    "/api/v1/development-environment/browser-feature": { data: { id: "browser", version: "153.0.8010.12", state: "running", installed: true, downloadCachePresent: true, revision: 5, downloadedBytes: 195926016, totalBytes: 195926016, mode: "headless", updatedAt: STAMP } },
    "/api/v1/development-environment/metrics": {
      data: {
        environmentId: fx.developmentEnvironment.id,
        state: "running",
        window: "15m",
        sampledAt: STAMP,
        cpuLimitMillis: 1000,
        cpuUsedMillis: 184,
        cpuUtilizationPercent: 18.4,
        memoryLimitBytes: 2048 * 1024 * 1024,
        memoryUsedBytes: 680 * 1024 * 1024,
        memoryUtilizationPercent: 33.2,
        storageLimitBytes: 10 * 1024 * 1024 * 1024,
        storageUsedBytes: Math.round(3.2 * 1024 * 1024 * 1024),
        storageUtilizationPercent: 32.0,
        points: [
          { timestamp: "2026-10-25T23:50:00Z", cpuUsedMillis: 140, cpuUtilizationPercent: 14.0, memoryUsedBytes: 580 * 1024 * 1024, memoryUtilizationPercent: 28.3 },
          { timestamp: "2026-10-25T23:54:00Z", cpuUsedMillis: 280, cpuUtilizationPercent: 28.0, memoryUsedBytes: 760 * 1024 * 1024, memoryUtilizationPercent: 37.1 },
          { timestamp: "2026-10-25T23:57:00Z", cpuUsedMillis: 210, cpuUtilizationPercent: 21.0, memoryUsedBytes: 710 * 1024 * 1024, memoryUtilizationPercent: 34.7 },
          { timestamp: STAMP, cpuUsedMillis: 184, cpuUtilizationPercent: 18.4, memoryUsedBytes: 680 * 1024 * 1024, memoryUtilizationPercent: 33.2 },
        ],
      },
    },
    "/api/v1/skybot/local-connector/status": { data: { state: "online", environmentTier: "companion", paired: true, online: true, deviceId: "mac-arm64-8821", deviceName: "Fixture-MacBook-Pro", revision: 3, dispatchedDirectories: [{ id: "d1", path: "/Users/fixture/Github/fusion-harness", label: "fusion-harness" }] } },
    "/api/v1/skybot/capabilities/list": { data: fx.skybotCapabilities },
    "/api/v1/workspace-access/member-directory": { data: [] },
    "/api/v1/chat/projects": { data: archivedProjectsFixture, total: archivedProjectsFixture.length },
    "/api/v1/chat/conversation-list": {
      data: archivedOnly ? archivedQuickChatsFixture : [],
      total: archivedOnly ? archivedQuickChatsFixture.length : 0,
    },
    "/api/v1/chat/inbox-list": { data: { items: [], total: 0 } },
    "/api/v1/interactions/item-list": { data: { items: [], coverage: "complete", count: 0, knownCount: 0, asOf: STAMP } },
    "/api/v1/task/queue-list": { data: [{ source: "task", id: fx.taskItem.taskId, title: fx.taskItem.title, status: fx.taskItem.status, createdAt: STAMP, task: fx.taskItem }], total: 1 },
    "/api/v1/task/list": { data: [fx.taskSnapshot], total: 1 },
    "/api/v1/task/get-snapshot": { data: fx.taskSnapshot },
    "/api/v1/task/question-list": { data: [] },
    "/api/v1/task/conversation-archive": { data: { status: "not_started" } },
    "/api/v1/flow/list": { data: [fx.flowDef], total: 1 },
    "/api/v1/cowork/wait-list": { data: [] },
    "/api/v1/cowork/run-list": { data: [] },
    "/api/v1/cowork/flow-summary-list": { data: [] },
    "/api/v1/environment-config/environments": { data: [] },
    "/api/v1/environment-config/environments/details": { data: [] },
    "/api/v1/work/overview": { data: fx.overview },
    "/api/v1/role-im/identity/status": { data: { bound: false } },
  };
}

function resolveApiResponse(pathname, search, fx, locale = "zh-CN") {
  const table = buildApiTable(fx, search, locale);
  if (table[pathname]) return { matched: true, body: { code: "ok", ...table[pathname] } };
  if (pathname.includes("knowledge-base/list-")) return { matched: true, body: { code: "ok", data: [fx.kb] } };
  if (pathname.includes("/skybot/subscriptions/")) return { matched: true, body: { code: "ok", data: { enabled: false, status: "unconfigured" } } };
  if (pathname.endsWith("/list") || pathname.includes("-list") || pathname.endsWith("/projects")) {
    return { matched: false, body: { code: "ok", data: [], total: 0 } };
  }
  return { matched: false, body: { code: "ok", data: {} } };
}

async function startStaticServer(distDir) {
  const indexHtml = await readFile(path.join(distDir, "index.html"));
  const server = createServer(async (req, res) => {
    const reqUrl = new URL(req.url || "/", "http://127.0.0.1");
    const relPath = decodeURIComponent(reqUrl.pathname).replace(/^\/+/, "");
    const candidate = path.resolve(distDir, relPath);
    const insideDist = candidate === distDir || candidate.startsWith(`${distDir}${path.sep}`);
    if (relPath && insideDist && existsSync(candidate) && path.extname(candidate)) {
      const content = await readFile(candidate);
      res.writeHead(200, { "content-type": MIME_TYPES[path.extname(candidate)] ?? "application/octet-stream" });
      res.end(content);
      return;
    }
    res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    res.end(indexHtml);
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { server, baseUrl: `http://127.0.0.1:${server.address().port}` };
}

async function attachApiMock(page, fx, report, locale = "zh-CN") {
  await page.route("**/auth/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === "GET" && url.pathname === "/auth/password") {
      return route.fulfill({ json: { hasPassword: true } });
    }
    if (req.method() === "GET" && url.pathname === "/auth/identity-link") {
      return route.fulfill({
        json: {
          hasPassword: true,
          canUnbind: true,
          activeProvider: { id: "feishu", name: locale === "en" ? "Feishu" : "飞书" },
          linked: { provider: "feishu", providerName: locale === "en" ? "Feishu" : "飞书", createdAt: STAMP },
        },
      });
    }
    return route.fulfill({ status: 404, json: { code: "not_found" } });
  });
  await page.route("**/api/v1/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === "POST" && url.pathname === "/api/v1/observability/task-trace") {
      return route.fulfill({ json: { code: "ok", data: { taskId: fx.taskSnapshot.taskId, traceId: "trace-1", availability: "unavailable", warnings: [], spans: [] } } });
    }
    if (req.method() === "POST" && url.pathname === "/api/v1/chat/configuration") {
      return route.fulfill({
        json: {
          code: "ok",
          data: {
            runtimes: [{ runtimeId: "pi", displayName: "Pi", requiresTokenCapacities: true, adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [] }],
            availableModels: { models: [{ modelRef: { gatewayId: "gw", model: "gpt-5.1-terra" }, displayName: "gpt-5.1-terra", modelId: "gpt-5.1-terra" }], defaultModelRef: { gatewayId: "gw", model: "gpt-5.1-terra" } },
          },
        },
      });
    }
    if (req.method() !== "GET") {
      report.writes.push(`${req.method()} ${url.pathname}`);
      return route.abort();
    }
    if (url.pathname === "/api/v1/console/state-events" || url.pathname === "/api/v1/task/events") {
      return route.fulfill({
        status: 200,
        headers: { "content-type": "text/event-stream; charset=utf-8", "cache-control": "no-cache" },
        body: url.pathname === "/api/v1/console/state-events" ? 'event: state.ready\ndata: {"versions":{},"modes":{}}\n\n' : "",
      });
    }
    const resolved = resolveApiResponse(url.pathname, url.searchParams, fx, locale);
    if (!resolved.matched && !report.unhandledRequests.includes(url.pathname)) {
      report.unhandledRequests.push(url.pathname);
    }
    return route.fulfill({ json: resolved.body });
  });
}

async function waitForRouteReady(page) {
  await page.waitForLoadState("networkidle", { timeout: 2500 }).catch(() => {});
  await page.locator('[data-slot="page-frame"], main, h1').first().waitFor({ timeout: 10000 }).catch(() => {});
  await page.waitForTimeout(350);
}

async function patrolRouteViewport(browser, baseUrl, fx, routeDef, width, locale, outDir, globalReport) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, deviceScaleFactor: 1 });
  await context.addInitScript((lang) => {
    window.localStorage.setItem("fusion-theme", "light");
    window.localStorage.setItem("fusion-language", lang);
  }, locale);
  const page = await context.newPage();
  const consoleErrors = [];
  page.on("console", (msg) => msg.type() === "error" && consoleErrors.push(msg.text()));
  page.on("pageerror", (err) => consoleErrors.push(String(err)));
  await attachApiMock(page, fx, globalReport, locale);
  await page.goto(`${baseUrl}${routeDef.path}`, { waitUntil: "domcontentloaded" });
  await waitForRouteReady(page);
  const suffix = locale === "zh-CN" ? "" : `-${locale}`;
  const screenshotPath = path.join(outDir, `${routeDef.name}-${width}${suffix}.png`);
  await page.screenshot({ path: screenshotPath, fullPage: true });
  const layoutInvariants = await evaluatePageLayout(page);
  await context.close();
  return {
    route: routeDef.name,
    path: routeDef.path,
    locale,
    viewport: width,
    screenshotPath,
    consoleErrors,
    layoutInvariants,
  };
}

function summarizeReport(results) {
  const ruleCounts = {};
  let totalViolations = 0;
  let totalConsoleErrors = 0;
  for (const item of results) {
    totalConsoleErrors += item.consoleErrors.length;
    totalViolations += item.layoutInvariants.violationCount;
    for (const v of item.layoutInvariants.violations) {
      ruleCounts[v.rule] = (ruleCounts[v.rule] ?? 0) + 1;
    }
  }
  return { totalChecks: results.length, totalViolations, totalConsoleErrors, ruleCounts };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (!existsSync(path.join(opts.distDir, "index.html"))) {
    throw new Error(`缺少 ${opts.distDir}/index.html，请先执行 pnpm --dir components/console/web build`);
  }
  await mkdir(opts.outDir, { recursive: true });
  const { chromium } = resolvePlaywrightCore();
  const chrome = resolveChromeExecutable();
  const fx = buildFixtures();
  const { server, baseUrl } = await startStaticServer(opts.distDir);
  const report = { generatedAt: new Date().toISOString(), viewports: opts.viewports, locales: opts.locales, routes: DEFAULT_ROUTES.map((r) => r.path), results: [], writes: [], unhandledRequests: [] };
  const browser = await chromium.launch({ executablePath: chrome, args: ["--no-sandbox"] });
  try {
    for (const locale of opts.locales) {
      for (const width of opts.viewports) {
        for (const routeDef of DEFAULT_ROUTES) {
          report.results.push(await patrolRouteViewport(browser, baseUrl, fx, routeDef, width, locale, opts.outDir, report));
        }
      }
    }
  } finally {
    await browser.close();
    server.close();
  }
  report.summary = summarizeReport(report.results);
  const reportPath = path.join(opts.outDir, "patrol-report.json");
  await writeFile(reportPath, JSON.stringify(report, null, 2));
  console.log(`Patrol finished: ${report.summary.totalChecks} checks, ${report.summary.totalViolations} layout violations, ${report.summary.totalConsoleErrors} console errors. Report: ${reportPath}`);
  if (opts.assertLayout && (report.summary.totalViolations > 0 || report.summary.totalConsoleErrors > 0)) {
    process.exit(1);
  }
}

await main();
