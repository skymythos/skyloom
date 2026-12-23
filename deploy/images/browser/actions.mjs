import { createInterface } from 'node:readline';
import { pathToFileURL } from 'node:url';
import { mark } from './actions-overlay.mjs';

const fields = new Set(['action', 'url', 'selector', 'role', 'name', 'text', 'key', 'x', 'y', 'deltaX', 'deltaY', 'screenshot']);
const limits = { url: 8192, selector: 2048, role: 128, name: 2048, text: 16384, key: 128 };
const labels = { observe: '观察页面', navigate: '打开页面', click: '点击', type: '输入', key: '按键', scroll: '滚动', screenshot: '截图' };

function fail(code) { throw Object.assign(new Error(code), { code }); }
export function validate(input) {
  if (!input || typeof input !== 'object' || Array.isArray(input) || Object.keys(input).some(k => !fields.has(k))) fail('INVALID_INPUT');
  if (!Object.hasOwn(labels, input.action)) fail('INVALID_INPUT');
  for (const [key, limit] of Object.entries(limits)) {
    if (input[key] !== undefined && (typeof input[key] !== 'string' || Buffer.byteLength(input[key]) > limit)) fail('INVALID_INPUT');
  }
  if (input.screenshot !== undefined && typeof input.screenshot !== 'boolean') fail('INVALID_INPUT');
  for (const key of ['x', 'y', 'deltaX', 'deltaY']) {
    if (input[key] !== undefined && (typeof input[key] !== 'number' || !Number.isFinite(input[key]))) fail('INVALID_INPUT');
  }
  const { action, url = '', selector = '', role = '', name = '', text = '', key = '', x, y, deltaX = 0, deltaY = 0 } = input;
  if ((x === undefined) !== (y === undefined) || (x !== undefined && (x < 0 || y < 0)) || Math.abs(deltaX) > 10000 || Math.abs(deltaY) > 10000) fail('INVALID_INPUT');
  const target = !!(selector || role || name || x !== undefined);
  const validTarget = !!(selector && !role && !name && x === undefined || !selector && role && name && x === undefined || !selector && !role && !name && x !== undefined);
  const motion = deltaX !== 0 || deltaY !== 0;
  if (action === 'navigate') {
    try {
      const parsed = new URL(url);
      if (url !== 'about:blank' && (!['http:', 'https:'].includes(parsed.protocol) || !parsed.hostname || parsed.username || parsed.password)) fail('INVALID_INPUT');
    } catch { fail('INVALID_INPUT'); }
    if (target || text || key || motion) fail('INVALID_INPUT');
  } else if (action === 'click') {
    if (!validTarget || url || text || key || motion) fail('INVALID_INPUT');
  } else if (action === 'type') {
    if (url || key || motion || (target && !validTarget)) fail('INVALID_INPUT');
  } else if (action === 'key') {
    if (!key.trim() || url || target || text || motion) fail('INVALID_INPUT');
  } else if (action === 'scroll') {
    if (url || target || text || key || !motion) fail('INVALID_INPUT');
  } else if (url || target || text || key || motion) fail('INVALID_INPUT');
  return input;
}

export function validateEndpoint(endpoint) {
  try {
    const u = new URL(endpoint);
    if (u.protocol !== 'ws:' || u.hostname !== '127.0.0.1' || !u.port || u.username || u.password || !/^\/devtools\/browser\/[^/?#]+$/.test(u.pathname) || u.search || u.hash) fail('INVALID_ENDPOINT');
  } catch { fail('INVALID_ENDPOINT'); }
}

function truncate(value, max) {
  const data = Buffer.from(value || '', 'utf8');
  if (data.length <= max) return value || '';
  // TextDecoder 避免将截断到半个 UTF-8 字符的字节输出成替换字符。
  return new TextDecoder('utf-8', { fatal: false }).decode(data.subarray(0, max)).replace(/\uFFFD$/, '');
}

async function currentPage(browser) {
  const context = browser.contexts()[0];
  if (!context) fail('NO_PAGE');
  const pages = context.pages().filter(p => !p.isClosed());
  if (!pages.length) fail('NO_PAGE');
  let page, visible;
  for (const candidate of pages) {
    try {
      const state = await candidate.evaluate(() => ({ focused: document.hasFocus(), visible: document.visibilityState === 'visible' }));
      if (state.focused) { page = candidate; break; }
      if (state.visible) visible = candidate;
    } catch { /* 页面可能正在关闭或导航。 */ }
  }
  page ||= visible || pages.filter(p => !p.isClosed()).at(-1);
  if (!page) fail('NO_PAGE');
  await page.bringToFront();
  page.setDefaultTimeout(5000);
  page.setDefaultNavigationTimeout(5000);
  return page;
}

async function pointFor(page, input) {
  if (input.x !== undefined) {
    const size = await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
    if (input.x >= size.width || input.y >= size.height) fail('INVALID_TARGET');
    return { x: input.x, y: input.y };
  }
  const locator = input.selector ? page.locator(input.selector) : page.getByRole(input.role, { name: input.name, exact: true });
  await locator.scrollIntoViewIfNeeded();
  await locator.click({ trial: true });
  const box = await locator.boundingBox();
  if (!box) fail('INVALID_TARGET');
  return { locator, box, x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

async function perform(page, input) {
  const { action } = input;
  let point = {};
  if (action === 'click' || action === 'type' && (input.selector || input.role || input.x !== undefined)) point = await pointFor(page, input);
  await mark(page, { ...point, label: labels[action] + '中' });
  await page.waitForTimeout(180);
  switch (action) {
    case 'navigate': await page.goto(input.url, { waitUntil: 'domcontentloaded' }); break;
    case 'click':
      if (point.locator) await point.locator.click(); else await page.mouse.click(point.x, point.y);
      break;
    case 'type':
      if (point.locator) { await point.locator.click(); await point.locator.fill(input.text ?? ''); }
      else { if (point.x !== undefined) await page.mouse.click(point.x, point.y); await page.keyboard.insertText(input.text ?? ''); }
      break;
    case 'key': await page.keyboard.press(input.key); break;
    case 'scroll': await page.mouse.wheel(input.deltaX ?? 0, input.deltaY ?? 0); break;
  }
  try { await mark(page, { ...point, label: labels[action] + '完成', state: 'done' }); } catch { /* 页面跳转时标记不应掩盖已完成的操作。 */ }
  await new Promise(resolve => setTimeout(resolve, 800));
}

async function run(input, endpoint) {
  validate(input); validateEndpoint(endpoint);
  const { chromium } = await import('./node_modules/playwright/index.mjs');
  const browser = await chromium.connectOverCDP(endpoint, { timeout: 5000 });
  let page;
  try {
    page = await currentPage(browser);
    try { await perform(page, input); }
    catch (error) {
      try { await mark(page, { label: labels[input.action] + '失败', state: 'failed' }); } catch { /* 页面可能已经关闭。 */ }
      throw error;
    }
    page = await currentPage(browser);
    const result = { action: input.action, url: truncate(page.url(), 8192), title: truncate(await page.title(), 2048), snapshot: truncate(await page.locator('body').ariaSnapshot({ timeout: 5000 }), 32768) };
    if (input.action === 'screenshot' || input.screenshot) {
      result.screenshot = (await page.screenshot({ type: 'png', scale: 'css', timeout: 5000 })).toString('base64');
      result.mimeType = 'image/png';
    }
    return result;
  } finally { await browser.close(); }
}

async function main() {
  try {
    const lines = createInterface({ input: process.stdin, crlfDelay: Infinity });
    let line;
    for await (const value of lines) { line = value; break; }
    if (!line || Buffer.byteLength(line) > 65536) fail('INVALID_INPUT');
    let input;
    try { input = JSON.parse(line); } catch { fail('INVALID_INPUT'); }
    const result = await run(input, process.argv[2] ?? process.env.FUSION_BROWSER_CDP_ENDPOINT);
    process.stdout.write(JSON.stringify(result) + '\n');
  } catch (error) {
    const code = ['INVALID_INPUT', 'INVALID_ENDPOINT', 'INVALID_TARGET', 'NO_PAGE'].includes(error?.code) ? error.code : 'BROWSER_ACTION_FAILED';
    process.stdout.write(JSON.stringify({ error: { code } }) + '\n');
    process.exitCode = 1;
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) await main();
