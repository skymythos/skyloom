import test from 'node:test';
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from './node_modules/playwright/index.mjs';
import { validate, validateEndpoint } from './actions.mjs';
import { mark } from './actions-overlay.mjs';

const script = fileURLToPath(new URL('./actions.mjs', import.meta.url));

test('输入和本地 CDP 地址边界', () => {
  validate({ action: 'click', role: 'button', name: '提交' });
  for (const input of [{ action: '__proto__' }, { action: 'click', selector: 'a', x: 1, y: 1 }, { action: 'navigate', url: 'file:///etc/passwd' }, { action: 'scroll', deltaY: 0 }]) {
    assert.throws(() => validate(input));
  }
  validateEndpoint('ws://127.0.0.1:1234/devtools/browser/abc');
  for (const endpoint of ['ws://example.com:1234/devtools/browser/abc', 'http://127.0.0.1:1234', 'ws://127.0.0.1:1234/devtools/page/abc']) assert.throws(() => validateEndpoint(endpoint));
});

function invoke(endpoint, input, useEnv = false) {
  const child = spawn(process.execPath, useEnv ? [script] : [script, endpoint], { env: { ...process.env, FUSION_BROWSER_CDP_ENDPOINT: endpoint }, stdio: ['pipe', 'pipe', 'pipe'] });
  let stdout = '', stderr = '';
  child.stdout.on('data', value => { stdout += value; });
  child.stderr.on('data', value => { stderr += value; });
  child.stdin.end(JSON.stringify(input) + '\n');
  return new Promise((resolve, reject) => {
    child.on('error', reject);
    child.on('close', code => {
      try { assert.equal(stderr, ''); assert.equal(stdout.trim().split('\n').length, 1); resolve({ code, body: JSON.parse(stdout) }); } catch (error) { reject(error); }
    });
  });
}

test('真实 Chrome 操作、截图和标记', { timeout: 60000 }, async t => {
  const executable = process.env.FUSION_TEST_CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  const profile = await mkdtemp(join(tmpdir(), 'fusion-action-test-'));
  const server = createServer((req, res) => {
    res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
    res.end(req.url === '/popup' ? '<!doctype html><title>新标签</title><button id="close" onclick="window.close()">关闭</button><p>新标签内容</p>' : '<!doctype html><title>测试页面</title><button onclick="this.textContent=\'已点击\';window.clicks=(window.clicks||0)+1">提交</button><input aria-label="姓名"><p>页面内容</p><a href="/popup" target="_blank">打开新标签</a>');
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const chrome = spawn(executable, [...(process.env.FUSION_TEST_HEADED ? [] : ['--headless=new']), ...(process.platform === 'linux' ? ['--no-sandbox', '--disable-dev-shm-usage'] : []), '--force-prefers-reduced-motion', '--force-device-scale-factor=2', '--disable-gpu', '--no-first-run', '--remote-debugging-port=0', `--user-data-dir=${profile}`, `http://127.0.0.1:${server.address().port}/`], { stdio: ['ignore', 'ignore', 'pipe'] });
  let browser;
  const chromeExited = new Promise(resolve => chrome.once('exit', resolve));
  t.after(async () => { await browser?.close(); chrome.kill('SIGTERM'); await chromeExited; chrome.stderr.destroy(); server.closeAllConnections(); server.close(); await rm(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }); });
  const endpoint = await new Promise((resolve, reject) => {
    let stderr = '';
    const timer = setTimeout(() => reject(new Error('Chrome CDP 启动超时')), 10000);
    chrome.on('error', reject);
    chrome.on('exit', code => reject(new Error(`Chrome 退出 ${code}`)));
    chrome.stderr.on('data', chunk => {
      stderr += chunk;
      const match = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (match) { clearTimeout(timer); resolve(match[1]); }
    });
  });
  browser = await chromium.connectOverCDP(endpoint);
  const page = browser.contexts()[0].pages()[0];
  await page.waitForLoadState('domcontentloaded');
  const clicking = invoke(endpoint, { action: 'click', role: 'button', name: '提交' });
  await page.waitForFunction(() => document.querySelector('#__fusion_browser_action_overlay__')?.shadowRoot?.querySelector('.status'));
  assert.equal(await page.locator('#__fusion_browser_action_overlay__').evaluate(el => getComputedStyle(el).pointerEvents), 'none');
  assert.equal(await page.locator('#__fusion_browser_action_overlay__').evaluate(el => el.getAttribute('aria-hidden')), 'true');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  assert.equal(await page.locator('#__fusion_browser_action_overlay__').evaluate(el => getComputedStyle(el.shadowRoot.querySelector('.cursor')).transitionDuration), '0s');
  const clicked = await clicking;
  assert.equal(clicked.code, 0);
  assert.match(clicked.body.snapshot, /已点击/);
  assert.equal(await page.locator('button').textContent(), '已点击');
  const typed = await invoke(endpoint, { action: 'type', role: 'textbox', name: '姓名', text: '中文输入' });
  assert.equal(typed.code, 0);
  assert.equal(await page.locator('input').inputValue(), '中文输入');
  const failed = await invoke(endpoint, { action: 'click', selector: 'button.missing' });
  assert.equal(failed.code, 1);
  assert.equal(failed.body.error.code, 'BROWSER_ACTION_FAILED');
  const ambiguous = await invoke(endpoint, { action: 'click', selector: 'button, input' });
  assert.equal(ambiguous.code, 1);
  assert.equal(await page.locator('button').textContent(), '已点击');
  const outside = await invoke(endpoint, { action: 'click', x: 100000, y: 1 });
  assert.equal(outside.body.error.code, 'INVALID_TARGET');
  const key = await invoke(endpoint, { action: 'key', key: 'End' });
  assert.equal(key.code, 0);
  const scroll = await invoke(endpoint, { action: 'scroll', deltaY: 100 });
  assert.equal(scroll.code, 0);
  const screenshot = await invoke(endpoint, { action: 'screenshot' });
  assert.equal(screenshot.code, 0);
  assert.equal(screenshot.body.mimeType, 'image/png');
  const png = Buffer.from(screenshot.body.screenshot, 'base64');
  assert.equal(png.subarray(0, 8).toString('hex'), '89504e470d0a1a0a');
  const size = await page.evaluate(() => ({ width: innerWidth, height: innerHeight, dpr: devicePixelRatio }));
  assert.equal(size.dpr, 2);
  assert.equal(png.readUInt32BE(16), size.width);
  assert.equal(png.readUInt32BE(20), size.height);
  const box = await page.locator('button').boundingBox();
  const coordinates = await invoke(endpoint, { action: 'click', x: box.x + box.width / 2, y: box.y + box.height / 2 });
  assert.equal(coordinates.code, 0);
  assert.equal(await page.evaluate(() => window.clicks), 2);
  assert.equal(page.isClosed(), false);
  await mark(page, { label: '准备点击', workingLifetime: 100 });
  await page.waitForFunction(() => !document.querySelector('#__fusion_browser_action_overlay__'), null, { timeout: 2000 });
  const newTab = browser.contexts()[0].waitForEvent('page');
  await page.evaluate(() => window.open('/popup', '_blank'));
  const background = await newTab;
  await background.waitForLoadState('domcontentloaded');
  await page.bringToFront();
  // 使用真实 Chrome 标签页，模拟地址栏聚焦导致所有 document 无焦点。
  for (const tab of [page, background]) await tab.evaluate(() => { document.hasFocus = () => false; });
  if (!process.env.FUSION_TEST_HEADED) await background.evaluate(() => { Object.defineProperty(document, 'visibilityState', { value: 'hidden' }); });
  assert.equal(await page.evaluate(() => document.visibilityState), 'visible');
  assert.equal(await background.evaluate(() => document.visibilityState), 'hidden');
  const observed = await invoke(endpoint, { action: 'observe' }, true);
  assert.equal(observed.code, 0);
  assert.equal(observed.body.title, '测试页面');
  const focusedScreenshot = await invoke(endpoint, { action: 'screenshot' });
  assert.equal(focusedScreenshot.body.title, '测试页面');
  await background.close();
  const opened = await invoke(endpoint, { action: 'click', selector: 'a[target="_blank"]' });
  assert.equal(opened.code, 0);
  assert.equal(opened.body.title, '新标签');
  assert.match(opened.body.snapshot, /新标签内容/);
  const closed = await invoke(endpoint, { action: 'click', selector: '#close' });
  assert.equal(closed.code, 0);
  assert.equal(closed.body.title, '测试页面');
});
