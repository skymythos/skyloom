// Production Inbox 浏览器验收；所有 API 由网络边界夹具响应，未知写入一律拒绝。
import assert from 'node:assert/strict';
import { mkdir, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { resolve } from 'node:path';
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright-core');
const label = process.env.RUN_LABEL || 'before';
assert.match(label, /^[a-z0-9-]+$/);
const out = resolve('output/playwright/coordination-inbox', label);
const scenario = process.env.SCENARIO || 'normal';
const interactions = process.env.INTERACTIONS === '1';
let waitResolved = false;
const stamp = '2026-10-27T08:00:00Z';
const workspaceId = 'fixture-workspace';
const approval = { itemId: 'acceptance-1', workspaceId, sourceKind: 'task_completion_approval', sourceRef: { resourceId: 'task-acceptance', requestId: 'request-1', workNodeId: 'node-1', executionGeneration: 1, artifactDigest: 'sha256:fixture' }, requestVersion: '1', viewRevision: '1', title: '验收本周客户进展汇总', state: 'pending', requestedAt: stamp, observedAt: stamp, freshness: 'fresh', actions: [{ actionId: 'approve', label: '通过验收', requiresReason: false }, { actionId: 'reject', label: '要求修改', requiresReason: true }], evidence: { name: '客户进展汇总.md', path: '/reports/weekly.md', digest: 'sha256:fixture' } };
const task = (status) => ({ id: `task-${status}`, source: 'task', title: '确认本周报告的统计范围', status, createdAt: stamp, task: { taskId: `task-${status}`, workspaceId, title: '确认本周报告的统计范围', status, createdAt: stamp, updatedAt: stamp, questions: status === 'paused' ? [{ id: 'task-question', questionId: 'task-question', userId: 'fixture-user', state: 'pending', question: '统计哪些客户？', text: '统计哪些客户？' }] : [] } });
const wait = { id: 'wait-1', workspaceId, definitionId: 'flow-daily', definitionName: '发布客户日报', runId: 'run-wait', nodeId: 'publish', stepName: '确认发送至客户频道', status: 'open', createdAt: stamp };
const triageItems = [
 { run: { id: 'triage-run-1', scheduleId: 'sched-daily', userId: 'fixture-user', workspaceId, generation: 1, idempotencyKey: 'k1', scheduledFor: stamp, collapsedCount: 0, status: 'completed', conversationId: 'conversation-skybot-triage', turnId: 'turn-triage', outcome: 'finding', triageState: 'pending_review', inboxTitle: '每日晨报：发现 2 个阻塞 PR', inboxSummary: 'PR #108 与 PR #112 存在失败单测，建议优先处理。', startedAt: stamp, finishedAt: stamp }, scheduleName: '每日晨报', sessionMode: 'fresh' },
];
const chatItems = [
 { id: 'chat-question', source: 'skybot', kind: 'question', state: 'pending', title: '请选择日报的统计范围', summary: '需要确认是否包含试用客户，之后会继续生成日报。', createdAt: stamp, sourceStatus: 'running', sourceRef: { resourceId: 'conversation-skybot', conversationId: 'conversation-skybot', turnId: 'turn-question' }, question: { id: 'question-1', userId: 'fixture-user', workspaceId, conversationId: 'conversation-skybot', turnId: 'turn-question', message: '日报需要包含哪些客户？', schema: { type: 'object', properties: { scope: { type: 'string', title: '客户范围', enum: ['全部客户', '付费客户'] } }, required: ['scope'] }, state: 'pending', waitState: 'waiting', deliveryState: 'pending', revision: 1, createdAt: stamp, expiresAt: '' }, followup: { turnId: 'turn-question', status: 'running', revision: 1 } },
 { id: 'chat-auth', source: 'skybot', kind: 'authorization', state: 'pending', title: '确认创建客户汇总任务', summary: '助手准备创建生成客户汇总表的任务。', createdAt: stamp, sourceStatus: 'running', sourceRef: { resourceId: 'conversation-skybot-auth', conversationId: 'conversation-skybot-auth', turnId: 'turn-auth' }, proposal: { id: 'proposal-1', conversationId: 'conversation-skybot-auth', turnId: 'turn-auth', workspaceId, userId: 'fixture-user', kind: 'task.create', summary: '创建客户汇总任务', payload: { title: '生成汇总表' }, status: 'pending', revision: 1, createdAt: stamp, updatedAt: stamp }, followup: { turnId: 'turn-auth', status: 'running', revision: 1 } },
];
function fixture(path, url) {
 if (path === '/api/v1/auth/me') return { userId: 'fixture-user', displayName: 'Fixture User', isAdmin: false, platformRole: 'member', workspaceMemberships: [{ workspaceId, workspaceName: 'Fixture Workspace', role: 'workspace_member' }], organizations: [], organizationMemberships: [] };
 if (path === '/api/v1/account/profile-get') return { userId: 'fixture-user', displayName: 'Fixture User', timezone: 'Asia/Shanghai', language: 'zh-CN', theme: 'light', revision: 1, userRevision: 1, updatedAt: stamp };
 if (path === '/api/v1/account/onboarding-get') return { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
 if (path === '/api/v1/account/onboarding-hidden-connectors') return { ids: [] };
 if (path === '/api/v1/development-environment/list') return [];
 if (path === '/api/v1/interactions/item-list') return { items: [approval], count: null, knownCount: 1, coverage: 'partial', asOf: stamp };
 if (path === '/api/v1/interactions/item-get') return approval;
 if (path === '/api/v1/cowork/wait-list') return waitResolved ? [] : [wait];
 if (path === '/api/v1/task/queue-list') return [task(url.searchParams.get('status') || 'paused')];
 if (path === `/api/v1/workspaces/${workspaceId}/skybot/schedules/triage`) return { items: triageItems, unreadCount: triageItems.length };
 if (path === '/api/v1/chat/inbox-list') return { items: chatItems.filter(item => (!url.searchParams.get('itemIds') || url.searchParams.get('itemIds').split(',').includes(item.id)) && (!url.searchParams.get('source') || url.searchParams.get('source') === item.source) && (!url.searchParams.get('kind') || url.searchParams.get('kind') === item.kind)), count: null, coverage: 'partial', asOf: stamp, sources: [{ source: 'skybot', status: 'ready', hasMore: false }], missingItemIds: [] };
 if (path === '/api/v1/cowork/run-get') return { id: 'run-wait', workspaceId, definitionId: 'flow-daily', status: 'running', updatedAt: stamp };
 if (path.endsWith('/list') || path.endsWith('-list') || path.endsWith('/questions')) return [];
 return {};
}
await mkdir(out, { recursive: true });
const report = { label, requests: [], rejectedWrites: [], mockedWrites: [], checks: [], pageErrors: [], layouts: [], failures: [] };
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true });
const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, colorScheme: 'light', reducedMotion: 'reduce' });
// SSE专用网络替身保持流打开，避免有限route.fulfill响应触发重连提示。
await page.addInitScript(() => {
 const originalFetch = window.fetch.bind(window);
 window.fetch = (input, init) => {
  const url = new URL(typeof input === 'string' ? input : input.url ?? String(input), location.origin);
  if (url.pathname !== '/api/v1/console/state-events') return originalFetch(input, init);
  const frame = { type: 'state.ready', eventId: 'fixture-ready', resourceId: 'fixture-workspace', revision: '1', payload: { versions: {}, modes: {}, topics: [] } };
  return Promise.resolve(new Response(new ReadableStream({ start(controller) { controller.enqueue(new TextEncoder().encode(`event: state.ready\ndata: ${JSON.stringify(frame)}\n\n`)); } }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } }));
 };
});
page.on('pageerror', error => report.pageErrors.push(error.message));
await page.route('**/*', route => new URL(route.request().url()).origin === new URL(process.env.PREVIEW_URL || 'http://127.0.0.1:4339').origin && route.request().method() === 'GET' ? route.continue() : route.abort());
await page.route('**/api/v1/**', async route => {
 const request = route.request(); const url = new URL(request.url());
 report.requests.push(`${request.method()} ${url.pathname}`);
 if (interactions && request.method() === 'POST' && url.pathname === '/api/v1/chat/question-respond') { const body = request.postDataJSON(); assert.equal(body.questionId, 'question-1'); assert.equal(body.expectedRevision, 1); assert.ok(request.headers()['idempotency-key']); assert.deepEqual(body.answers, { scope: '付费客户' }); report.mockedWrites.push({ path: url.pathname, body }); chatItems[0].state = 'resolved'; chatItems[0].question = { ...chatItems[0].question, state: 'answered', revision: 2, answers: body.answers }; return route.fulfill({ status: 200, json: { code: 'ok', info: '', data: null } }); }
 if (interactions && request.method() === 'POST' && url.pathname === '/api/v1/cowork/wait-resolve') { const body = request.postDataJSON(); assert.equal(body.waitId, 'wait-1'); assert.equal(body.decision, 'approve'); assert.ok(request.headers()['idempotency-key']); report.mockedWrites.push({ path: url.pathname, body }); waitResolved = true; return route.fulfill({ status: 200, json: { code: 'ok', info: '', data: { ...wait, status: 'resolved' } } }); }
 if (request.method() !== 'GET') { report.rejectedWrites.push(`${request.method()} ${url.pathname}`); return route.fulfill({ status: 405, json: { code: 'fixture.read_only', info: 'Writes are blocked', data: null } }); }
 if (url.pathname === '/api/v1/console/state-events') return route.fulfill({ status: 404, json: { code: 'fixture.legacy', info: '', data: null } });
 if (scenario === 'failed' && /\/(chat\/inbox-list|interactions\/item-list|cowork\/wait-list|task\/queue-list|skybot\/schedules\/triage)$/.test(url.pathname)) return route.fulfill({ status: 503, json: { code: 'fixture.unavailable', info: 'Fixture source unavailable', data: null } });
 let data = fixture(url.pathname, url);
 if (scenario === 'empty') { if (['/api/v1/chat/inbox-list', '/api/v1/interactions/item-list'].includes(url.pathname)) data = { ...data, items: [] }; if (url.pathname.endsWith('/skybot/schedules/triage')) data = { items: [], unreadCount: 0 }; if (['/api/v1/cowork/wait-list','/api/v1/task/queue-list'].includes(url.pathname)) data = []; }
 if (scenario === 'sandbox-starting' || scenario === 'sandbox-stopped') {
  const reason = scenario === 'sandbox-starting' ? 'sandbox_starting' : 'sandbox_stopped';
  if (url.pathname === '/api/v1/chat/inbox-list') data = { ...data, items: [], sources: [{ source: 'skybot', status: 'unavailable', reason, hasMore: false }] };
  if (url.pathname === '/api/v1/interactions/item-list') data = { ...data, items: [] };
  if (url.pathname.endsWith('/skybot/schedules/triage')) data = { items: [], unreadCount: 0 };
  if (['/api/v1/cowork/wait-list', '/api/v1/task/queue-list'].includes(url.pathname)) data = [];
 }
 await route.fulfill({ status: 200, json: { code: 'ok', info: '', data, ...(url.pathname === '/api/v1/task/queue-list' ? { total: scenario === 'empty' ? 0 : 1 } : {}) } });
});
try {
 await page.goto(`${process.env.PREVIEW_URL || 'http://127.0.0.1:4339'}/w/${workspaceId}/inbox`, { waitUntil: 'networkidle' });
 for (const width of [1024, 1440, 1920, 2300]) {
  await page.setViewportSize({ width, height: 900 });
  await page.screenshot({ path: resolve(out, `inbox-${width}.png`), fullPage: true });
  const layout = await page.evaluate(() => ({ width: innerWidth, horizontalOverflow: document.documentElement.scrollWidth > innerWidth, bodyText: document.body.innerText, elements: [...document.querySelectorAll('h1,h2,main,table,thead,tbody tr:first-child td,[role="tablist"]')].map(el => { const rect = el.getBoundingClientRect(); const css = getComputedStyle(el); return { tag: el.tagName, text: el.textContent.slice(0, 100), x: rect.x, y: rect.y, width: rect.width, height: rect.height, fontSize: css.fontSize, lineHeight: css.lineHeight, padding: css.padding, gap: css.gap }; }) }));
  report.layouts.push(layout);
  if (interactions) {
   const itemTrigger=page.getByRole('button', { name: /^请选择日报的统计范围/ });
   await itemTrigger.focus();
   await page.keyboard.press('Enter');
   const detail = page.getByRole('region', { name: '事项详情' });
   await detail.getByText('日报需要包含哪些客户？', { exact: true }).waitFor();
   await page.screenshot({ path: resolve(out, `inbox-detail-${width}.png`), fullPage: true });
   layout.detail = await detail.evaluate(el => { const r=el.getBoundingClientRect(); return { x:r.x,y:r.y,width:r.width,height:r.height,scrollWidth:el.scrollWidth,clientWidth:el.clientWidth,fontSize:getComputedStyle(el).fontSize }; });
   assert.ok(layout.detail.x >= 0 && layout.detail.x + layout.detail.width <= width + 1);
   await detail.getByRole('button', { name: '关闭', exact: true }).click();
   await page.waitForFunction(el => el === document.activeElement, await itemTrigger.elementHandle(), { timeout: 1500 });
   assert.equal(await itemTrigger.evaluate(el => el === document.activeElement), true, '关闭详情应回焦原事项按钮');
  }
  if (layout.horizontalOverflow) report.failures.push(`Horizontal overflow at ${width}`);
 }
 if (interactions) {
  await page.setViewportSize({ width: 1440, height: 900 });
  const search = page.getByRole('textbox', { name: '搜索已加载的事项' });
  await page.getByRole('button', { name: /^请选择日报的统计范围/ }).click();
  let questionDetail=page.getByRole('region', { name: '事项详情' });
  await questionDetail.getByRole('radio', { name: '付费客户', exact: true }).click();
  await page.getByRole('button', { name: /^确认创建客户汇总任务/ }).click();
  await page.getByRole('button', { name: /^请选择日报的统计范围/ }).click();
  assert.equal(await page.getByRole('region', { name: '事项详情' }).getByRole('radio', { name: '付费客户', exact: true }).isChecked(), true);
  report.checks.push('切换事项后保留问题草稿');
  await page.getByRole('region', { name: '事项详情' }).getByRole('button', { name: '提交回答', exact: true }).click();
  await page.getByRole('region', { name: '事项详情' }).getByRole('button', { name: '取消跟进', exact: true }).waitFor();
  report.checks.push('原生问题经question-respond提交原revision与answers，成功自动跟进');
  await page.getByRole('region', { name: '事项详情' }).getByRole('button', { name: '关闭', exact: true }).click();
  await search.fill('不会命中的检索词');
  await page.getByRole('button', { name: /^请选择日报的统计范围/ }).waitFor({ state: 'hidden' });
  await page.screenshot({ path: resolve(out, 'search-empty.png'), fullPage: true });
  await search.fill('');
  await page.getByRole('combobox', { name: '来源', exact: true }).focus();
  await page.keyboard.press('Enter');
  await page.getByRole('option', { name: '全部来源', exact: true }).waitFor();
  await page.keyboard.press('Home');
  await page.waitForFunction(() => document.activeElement?.textContent === '全部来源');
  await page.keyboard.press('ArrowDown');
  await page.waitForFunction(() => document.activeElement?.textContent === 'SkyBot');
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: /^请选择日报的统计范围/ }).waitFor();
  await page.getByRole('button', { name: /^发布客户日报/ }).waitFor({ state: 'hidden' });
  report.checks.push('键盘来源选择器选SkyBot后只显示SkyBot，搜索空态后可恢复');
  await page.getByRole('combobox', { name: '来源', exact: true }).click();
  await page.getByRole('option', { name: '全部来源', exact: true }).click();
  await page.getByRole('button', { name: /^发布客户日报/ }).click();
  const detail=page.getByRole('region', { name: '事项详情' });
  await detail.getByRole('button', { name: '批准', exact: true }).click();
  await detail.getByRole('button', { name: '取消跟进', exact: true }).waitFor();
  await page.getByRole('link', { name: '我在跟进', exact: true }).click();
  await page.getByRole('row').filter({ hasText: '发布客户日报' }).getByText('执行中', { exact: true }).waitFor();
  await page.screenshot({ path: resolve(out, 'following-running.png'), fullPage: true });
  report.checks.push('Automation批准通过mock API且自动跟进；原run-get状态running显示执行中');
  await page.getByRole('button', { name: /^请选择日报的统计范围/ }).click();
  await page.getByRole('region', { name: '事项详情' }).getByText('执行中', { exact: true }).waitFor();
  await page.screenshot({ path: resolve(out, 'following-native-detail.png'), fullPage: true });
  report.checks.push('已回答事项保持原事项处理状态与最新轮次执行状态的区分');
 }
} catch (error) { report.failures.push(error.stack || String(error)); }
finally { await writeFile(resolve(out, 'report.json'), JSON.stringify(report, null, 2)); await browser.close(); }
console.log(JSON.stringify({ out, failures: report.failures, pageErrors: report.pageErrors, rejectedWrites: report.rejectedWrites }));
assert.equal(report.failures.length, 0);
assert.equal(report.pageErrors.length, 0);
assert.equal(report.rejectedWrites.length, 0);
