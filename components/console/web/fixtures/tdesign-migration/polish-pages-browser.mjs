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
const out = resolve(here, `../../../../../output/verification/impeccable-polish/${label}`);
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
const browser = await chromium.launch({executablePath:chrome,headless:true});
const report = {evidence:'production UI with isolated read-only HTTP fixtures; not backend E2E',layouts:[],errors:[],writes:[]};
await mkdir(out,{recursive:true});
try {
 const page=await browser.newPage();page.on('pageerror',e=>report.errors.push(e.message));
 await page.route('**/api/v1/**',async route=>{
  const req=route.request(),url=new URL(req.url()),path=url.pathname;
  if(req.method()!=='GET'){report.writes.push(path);return route.fulfill({status:405,json:{code:'fixture.read_only',data:null}});}
  if(path==='/api/v1/console/state-events')return route.fulfill({status:404,body:''});
  const target=path.includes('knowledge-base/list-')||path==='/api/v1/work/overview'||path==='/api/v1/capability/list'||path==='/api/v1/capability/skill-draft-list'||path==='/api/v1/marketplace/asset-list';
  if(target&&state==='error')return route.fulfill({status:503,json:{code:'fixture.unavailable',info:'Fixture source unavailable',data:null}});
  let data;
  if(path==='/api/v1/work/overview')data=state==='empty'?{...overview,items:[],total:0,counts:{},succeeded:0,successRate:null}:{...overview,items:[state==='long'?{...work,title:'需求与实现边界'.repeat(12),projectId:'project-'+ 'long'.repeat(20)}:work]};
  else if(path.includes('knowledge-base/list-'))data=state==='empty'?[]:[state==='long'?{...kb,name:'KnowledgeIdentifier'.repeat(12),description:'LongUnbrokenDescription'.repeat(20)}:kb];
  else if(path==='/api/v1/chat/projects')data=[];
  else {data=apiFixture(path,url.searchParams).data;if(state==='empty'&&target)data=[];if(state==='long'&&path==='/api/v1/capability/list')data=capabilities.map(c=>({...c,displayName:'能力与交付规范'.repeat(8),tags:{...c.tags,description:'LongUnbrokenDescription'.repeat(20),categories:'LongCategory'.repeat(12)}}));}
  return route.fulfill({json:{code:'ok',data}});
 });
 for(const target of (process.env.INTERACTIONS_ONLY ? [] : pages))for(const scenario of ['content','long','empty','error'])for(const width of [1024,1440,1920]){
  state=scenario;await page.setViewportSize({width,height:1000});
  await page.goto(`${base}/w/${workspaceId}/${target.path}`,{waitUntil:'networkidle'});
  await page.getByRole('heading',{level:1,name:target.heading,exact:true}).waitFor();
  await page.evaluate(()=>document.fonts.ready);
  if(scenario==='empty'||scenario==='error')assert.equal(await page.locator('[data-slot="page-frame"] tbody tr').count(),0,`${target.name} ${scenario} must not show stale rows`);
  if(scenario==='error')assert(await page.locator('[data-slot="page-frame"] [role="alert"], [data-slot="page-frame"] [data-kind="error"]').count()>0);
  const layout=await page.locator('[data-slot="page-frame"]').evaluate(el=>({width:innerWidth,overflow:document.documentElement.scrollWidth>innerWidth,heading:getComputedStyle(el.querySelector('h1')).fontSize,tableScroll:[...el.querySelectorAll('table')].map(t=>({width:t.getBoundingClientRect().width,scroll:t.parentElement.scrollWidth>t.parentElement.clientWidth})),cellOverflow:[...el.querySelectorAll('td')].filter(c=>c.scrollWidth>c.clientWidth+2).length,overflowCells:[...el.querySelectorAll('td')].flatMap((c,index)=>c.scrollWidth>c.clientWidth+2?[{index,text:c.textContent.slice(0,40),width:c.clientWidth,scroll:c.scrollWidth}]:[])}));
  assert.equal(layout.overflow,false,JSON.stringify({target,scenario,layout}));
  report.layouts.push({page:target.name,state:scenario,...layout});
  await page.screenshot({path:resolve(out,`${target.name}-${scenario}-${width}.png`),fullPage:true});
 }

 if(label==='after'||process.env.INTERACTIONS_ONLY){
  report.interactions=[];
  for(const target of pages){
   state='content';await page.setViewportSize({width:1440,height:1000});await page.goto(`${base}/w/${workspaceId}/${target.path}`,{waitUntil:'networkidle'});
   const frame=page.locator('[data-slot="page-frame"]');
   const input=target.name==='marketplace'?frame.getByRole('textbox').first():frame.locator('[data-slot="page-search"] input').first();
   await input.fill('zz-no-matching-polish');
   if(target.name==='overview'){
    await page.waitForURL('**/*query=zz-no-matching-polish*');
    await frame.getByRole('button',{name:'清除筛选',exact:true}).click();
    assert.equal(new URL(page.url()).searchParams.has('query'),false);
    await frame.getByRole('button',{name:'更多筛选',exact:true}).click();
    const fields=await frame.locator('[data-slot="page-toolbar"]').last().locator('input,button[role="combobox"]').evaluateAll(nodes=>nodes.map(n=>({name:n.getAttribute('aria-label'),top:n.getBoundingClientRect().top,bottom:n.getBoundingClientRect().bottom})));
    assert(fields.length>=4);assert(Math.max(...fields.map(f=>f.bottom))-Math.min(...fields.map(f=>f.bottom))<2);
   }else{
    await page.waitForTimeout(150);
    assert.equal(await frame.locator('tbody tr').count(),0);
    await input.fill('');await frame.locator('tbody tr').first().waitFor();
   }
   const link=frame.locator('tbody a').first();await page.keyboard.press('Tab');await link.focus();
   const focus=await link.evaluate(el=>({active:document.activeElement===el,focusVisible:el.matches(':focus-visible'),outline:getComputedStyle(el).outlineStyle,shadow:getComputedStyle(el).boxShadow}));
   assert(focus.active);assert(focus.outline!=='none'||focus.shadow!=='none');
   accountProfile.theme='dark';
   await page.evaluate(()=>localStorage.setItem('fusion-theme','dark'));
   await page.reload({waitUntil:'networkidle'});
   await page.screenshot({path:resolve(out,`${target.name}-dark-1440.png`),fullPage:true});
   accountProfile.theme='light';
   await page.evaluate(()=>localStorage.setItem('fusion-theme','light'));
   report.interactions.push({page:target.name,filterReset:true,keyboardFocus:focus,darkThemeCaptured:true});
  }
  assert(report.layouts.filter(x=>x.state==='long').every(x=>x.cellOverflow===0),'Long cell overflow must be fixed');
 }
 assert.deepEqual(report.errors,[]);assert.deepEqual(report.writes,[]);
}finally{await writeFile(resolve(out,'report.json'),JSON.stringify(report,null,2));await browser.close();}
