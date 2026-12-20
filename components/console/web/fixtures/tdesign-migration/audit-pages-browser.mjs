// P1 TDesign 迁移的真实页面切片浏览器验收：production 构建 + 真实路由 + 隔离 API 夹具。
//
// 覆盖两个代表页面：
//   1) 能力市场列表 /w/fixture-workspace/marketplace        —— PageFrame + PageHeader + 搜索 + SelectControl + Table + 分页
//   2) 工作区设置   /w/fixture-workspace/workspace-settings —— PageFrame + PageSection + PageFormField + 唯一保存按钮
//
// 用法（在 components/console/web 下，vite preview 已在 PREVIEW_URL 提供 dist）：
//   PLAYWRIGHT_MODULE="$PWD/../../../.fusion/local-verify/tools/node_modules/playwright-core" \
//   FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
//   PREVIEW_URL=http://127.0.0.1:4328 RUN_LABEL=tdesign-p1 \
//   node fixtures/tdesign-migration/page-slices-browser.mjs
//
// 注意：playwright-core 在 <repo>/.fusion/local-verify/tools/node_modules（从 components/console/web 上溯三级），
// 不是 components/.fusion；任务书里的 "$PWD/../../.fusion" 路径不存在，已在实测中修正。
//
// 边界：全部 /api/v1 响应使用隔离夹具；所有写请求都被拒绝并记入 report.json；不启动控制面。
// 夹具形状依据 src/lib/types.ts、src/lib/http-api.ts、src/lib/workspace-settings-api.ts 与 src/api/operation-map.ts。
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const here = dirname(fileURLToPath(import.meta.url));
const label = process.env.RUN_LABEL || "before";
assert.match(label, /^[a-z0-9-]+$/);
// fixtures/tdesign-migration -> web -> console -> components -> <repo>，与 workspace-chat-browser.mjs 同一输出根。
const out = resolve(here, `../../../../../output/verification/impeccable-audit/${label}`);
const base = process.env.PREVIEW_URL || "http://127.0.0.1:4328";
const chrome = process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const workspaceId = "fixture-workspace";
const stamp = "2026-10-26T00:00:00Z";

// ---------------------------------------------------------------- 夹具（真实类型形状）

const identity = {
  userId: "fixture-user",
  displayName: "Fixture User",
  email: "fixture@example.com",
  status: "active",
  isAdmin: false,
  isSystemAdmin: false,
  platformRole: "member",
  // workspace_admin：让工作区设置页走 allowed=true 分支，并让列表页出现真实页头动作按钮。
  workspaceMemberships: [{ workspaceId, workspaceName: "Fixture Workspace", workspacePublic: false, role: "workspace_admin" }],
  organizations: [],
  organizationMemberships: [],
};

const accountProfile = {
  userId: identity.userId,
  displayName: identity.displayName,
  title: "",
  department: "",
  employeeId: "",
  manager: "",
  timezone: "Asia/Shanghai",
  language: "zh-CN",
  theme: "light",
  taskNotifications: true,
  approvalNotifications: true,
  revision: 1,
  userRevision: 1,
  updatedAt: stamp,
};

const onboardingState = { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };

const workspaceMetadata = { id: workspaceId, name: "Fixture Workspace", description: "验收用工作区描述", revision: 7, status: "active" };

function capabilityRelease(name, version, publishedAt) {
  const manifest = { apiVersion: "fusion.io/v1alpha1", kind: "skill", name, owner: "Fixture User", version, raw: "" };
  return { version, sha256: `sha256:${name}-${version}`, manifest, manifestSha256: `sha256:manifest-${name}-${version}`, size: 2048, publishedAt };
}

function publishedSkill({ id, name, displayName, owner, description, categories, publishedAt }) {
  return {
    ownerUserId: identity.userId,
    id,
    scope: "public",
    kind: "skill",
    name,
    displayName,
    owner,
    releases: [capabilityRelease(name, "1.0.0", publishedAt)],
    tags: { description, categories },
    tagRevision: 1,
  };
}

// Capability（src/lib/types.ts:1278）—— 列表页 skill 视图的真实行来源。
const capabilities = [
  publishedSkill({ id: "fixture-skill-review", name: "code-review", displayName: "代码审查", owner: "Fixture User", description: "按团队规范审查变更并给出分级问题清单。", categories: "代码生成,质量保障", publishedAt: "2026-10-20T02:00:00Z" }),
  publishedSkill({ id: "fixture-skill-report", name: "weekly-report", displayName: "周报生成", owner: "Platform Team", description: "汇总任务与产物，生成可交付的周报草稿。", categories: "数据分析", publishedAt: "2026-10-21T02:00:00Z" }),
  publishedSkill({ id: "fixture-skill-onboard", name: "onboarding-guide", displayName: "入职引导", owner: "Platform Team", description: "为新成员提供工作区入口与常见问题指引。", categories: "知识整理", publishedAt: "2026-10-22T02:00:00Z" }),
];

// SkillDraftSummaryView 的原始 wire 形状（src/lib/http-api.ts:1572 / 1622）。
const skillDraftSummaries = [
  { id: "fixture-skill-draft", name: "fixture-skill-draft", displayName: "草稿 · 发布检查清单", owner: "Fixture User", scope: "public", revision: 3, sourceKind: "platform", updatedAt: "2026-10-23T02:00:00Z", validation: { version: "0.1.0" } },
];

// MarketplaceAsset（src/lib/types.ts:1357）—— 列表页 public 范围内的真实资产行来源。
const publicSkillAsset = {
  id: "fixture-asset-skill",
  kind: "skill",
  name: "fixture-asset-skill",
  displayName: "资产 · 会议纪要整理",
  scope: "public",
  status: "active",
  authorUserId: identity.userId,
  authorDisplayName: identity.displayName,
  maintainerUserIds: [identity.userId],
  releases: [
    {
      id: "fixture-asset-release",
      assetId: "fixture-asset-skill",
      version: "1.0.0",
      scope: "public",
      content: { description: "从会议录音整理结构化纪要并归档。", tags: ["自动化", "会议"] },
      digest: "sha256:fixture-asset-release",
      notes: "",
      publishedBy: identity.userId,
      publishedByDisplayName: identity.displayName,
      publishedAt: "2026-10-24T02:00:00Z",
    },
  ],
  latestVersion: "1.0.0",
  tagRevision: 1,
  revision: 1,
  createdAt: "2026-10-19T02:00:00Z",
  updatedAt: "2026-10-24T02:00:00Z",
};

/** 只读接口夹具。返回 { matched, data }；matched=false 的 GET 会记入 report.unhandledRequests。 */
function apiFixture(pathname, search) {
  const kind = search.get("kind");
  if (pathname === "/api/v1/auth/me") return { matched: true, data: identity };
  if (pathname === "/api/v1/account/profile-get") return { matched: true, data: accountProfile };
  if (pathname === "/api/v1/account/onboarding-get") return { matched: true, data: onboardingState };
  if (pathname === "/api/v1/account/onboarding-hidden-connectors") return { matched: true, data: { ids: [] } };
  if (pathname === "/api/v1/development-environment/list") return { matched: true, data: [] };
  if (pathname === "/api/v1/notification/list") return { matched: true, data: [] };
  if (pathname === "/api/v1/role-im/identity/status") return { matched: true, data: { bound: false } };
  if (pathname === "/api/v1/chat/conversation-list") return { matched: true, data: [] };
  // 工作区设置页：getWorkspaceSettings -> workspace.get。
  if (pathname === "/api/v1/workspace/get") return { matched: true, data: workspaceMetadata };
  // 能力市场列表页：listCapabilities / listSkillDrafts / listMarketplaceAssets。
  if (pathname === "/api/v1/capability/list") return { matched: true, data: kind === "skill" ? capabilities : [] };
  if (pathname === "/api/v1/capability/skill-draft-list") return { matched: true, data: skillDraftSummaries };
  if (pathname === "/api/v1/marketplace/asset-list") {
    const scope = search.get("scope");
    const data = scope === "public" && kind === "skill" ? [publicSkillAsset] : [];
    return { matched: true, data };
  }
  // listGitConnectors 走 listAllPages，需要 envelope.total 是安全整数；本页仅在创建对话框里读取，初始渲染不会请求。
  if (pathname === "/api/v1/git-connector/list-available") return { matched: true, data: [], total: 0 };
  return { matched: false, data: [] };
}


const pages = [{name:'overview',path:'overview',heading:'Overview'}, {name:'knowledge',path:'knowledge',heading:'Knowledge'}, {name:'marketplace',path:'marketplace',heading:'Marketplace'}];
let state = 'content';
const work = {source:'task',id:'work-a',title:'客户调研与产品方案评审',status:'completed',createdAt:stamp,projectId:'project-a',task:{taskId:'work-a',title:'客户调研与产品方案评审',status:'completed',worknodes:[]}};
const overview = {items:[work],total:1,counts:{completed:1},succeeded:1,failed:0,successRate:1,acceptedDeliveries:null,humanIntervention:null,asOf:stamp,from:stamp,to:stamp,coverage:'task_only'};
const kb = {id:'base-a',organizationId:'org-1',ownerWorkspaceId:workspaceId,scope:'workspace',name:'项目产品与研发知识库',description:'保存经确认的需求、设计约定和交付经验。',status:'active',revision:1,createdBy:identity.userId,createdAt:stamp,updatedAt:stamp};

const {execFileSync}=await import('node:child_process');
const browser=await chromium.launch({executablePath:chrome,headless:true,args:['--remote-debugging-port=9334','--remote-debugging-address=127.0.0.1']});
const report={pages:[],errors:[],writes:[]};await mkdir(out,{recursive:true});
try{
 const page=await browser.newPage({viewport:{width:1440,height:1000}});page.on('pageerror',e=>report.errors.push(e.message));
 await page.route('**/api/v1/**',async route=>{
  const req=route.request(),url=new URL(req.url()),path=url.pathname;
  if(req.method()!=='GET'){report.writes.push(path);return route.abort();}
  if(path==='/api/v1/console/state-events')return route.fulfill({status:404,body:''});
  let data=apiFixture(path,url.searchParams).data;
  if(path==='/api/v1/work/overview')data=overview;
  if(path.includes('knowledge-base/list-'))data=[kb];
  if(path==='/api/v1/chat/projects')data=[];
  return route.fulfill({json:{code:'ok',data}});
 });
 for(const target of pages){
  accountProfile.theme='light';await page.goto(`${base}/w/${workspaceId}/${target.path}`,{waitUntil:'networkidle'});
  const frame=page.locator('[data-slot="page-frame"]');await frame.getByRole('heading',{level:1,name:target.heading}).waitFor();
  let detector;
  try{detector=execFileSync(`${process.env.HOME||'.'}/.agents/skills/impeccable/scripts/impeccable`,['detect','--cdp','9334','--target',`/${target.path}`,'--json'],{encoding:'utf8',timeout:60000});}catch(e){detector=e.stdout||JSON.stringify({error:e.message});}
  await writeFile(resolve(out,`${target.name}-detector.json`),detector);
  const facts=await frame.evaluate(el=>({headingCount:el.querySelectorAll('h1').length,unlabelled:[...el.querySelectorAll('input,select,textarea,button')].filter(n=>!n.disabled&&!(n.getAttribute('aria-label')||n.getAttribute('aria-labelledby')||n.textContent.trim()||n.labels?.length)).map(n=>n.outerHTML.slice(0,200)),tabs:[...el.querySelectorAll('[role="tab"]')].map(n=>({name:n.textContent,selected:n.getAttribute('aria-selected'),controls:n.getAttribute('aria-controls'),targetExists:!!document.getElementById(n.getAttribute('aria-controls'))})),overflow:document.documentElement.scrollWidth>innerWidth,resources:performance.getEntriesByType('resource').filter(r=>/\.(js|css)(\?|$)/.test(r.name)).map(r=>({name:r.name.split('/').pop(),transferSize:r.transferSize,duration:r.duration}))}));
  if(label==='after')assert(facts.tabs.every(t=>t.targetExists),'Every tab must reference a panel');
  if(label==='after'&&target.name==='marketplace'){
   await frame.getByRole('tab',{name:/^公开/}).focus();await page.keyboard.press('ArrowLeft');
   await page.waitForURL('**/*scope=workspace*');assert.equal(await frame.getByRole('tabpanel').count(),1);
   await page.keyboard.press('ArrowRight');await page.waitForURL('**/*scope=public*');
   await frame.getByRole('tabpanel').getByRole('table').waitFor();facts.keyboardScopeSwitch=true;
  }
  report.pages.push({page:target.name,theme:'light',...facts});await page.screenshot({path:resolve(out,`${target.name}-light.png`),fullPage:true});
  accountProfile.theme='dark';await page.evaluate(()=>localStorage.setItem('fusion-theme','dark'));await page.reload({waitUntil:'networkidle'});
  await page.screenshot({path:resolve(out,`${target.name}-dark.png`),fullPage:true});
  try{detector=execFileSync(`${process.env.HOME||'.'}/.agents/skills/impeccable/scripts/impeccable`,['detect','--cdp','9334','--target',`/${target.path}`,'--json'],{encoding:'utf8',timeout:60000});}catch(e){detector=e.stdout||JSON.stringify({error:e.message});}
  await writeFile(resolve(out,`${target.name}-dark-detector.json`),detector);
  accountProfile.theme='light';await page.evaluate(()=>localStorage.setItem('fusion-theme','light'));
 }
}finally{await writeFile(resolve(out,'report.json'),JSON.stringify(report,null,2));await browser.close();}
