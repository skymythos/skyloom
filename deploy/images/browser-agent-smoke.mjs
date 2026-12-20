import assert from 'node:assert/strict';
import { createInterface } from 'node:readline';
import { chromium } from '/opt/fusion/browser/node_modules/playwright/index.mjs';

const [agentEndpoint, previewEndpoint, viewURL, evidence] = process.argv.slice(2);
const agent = await chromium.connectOverCDP(agentEndpoint, { noDefaults: true });
const preview = await chromium.connectOverCDP(previewEndpoint, { noDefaults: true });
const preserved = await agent.newPage();
await preserved.goto('about:blank');
await preserved.evaluate(() => { window.smokePreserved = 'agent-browser-intact'; });
const viewer = await agent.newPage({ viewport: { width: 1440, height: 1000 } });
const page = preview.contexts()[0].pages()[0];
try {
  await viewer.goto(`${viewURL}/vnc.html?autoconnect=true&resize=scale&path=websockify`);
  await viewer.waitForFunction(() => document.documentElement.classList.contains('noVNC_connected'), null, { timeout: 20000 });
  const canvas = viewer.locator('#noVNC_container canvas');
  await canvas.waitFor();
  const canvasBox = await canvas.boundingBox();
  assert.ok(canvasBox);
  const canvasSize = await canvas.evaluate(element => ({ width: element.width, height: element.height }));
  async function clickRemote() {
    const target = await page.locator('#action').evaluate(element => {
      const rect = element.getBoundingClientRect();
      return { x: screenX + rect.x + rect.width / 2 + (outerWidth - innerWidth) / 2, y: screenY + rect.y + rect.height / 2 + outerHeight - innerHeight };
    });
    await viewer.mouse.click(canvasBox.x + target.x * canvasBox.width / canvasSize.width, canvasBox.y + target.y * canvasBox.height / canvasSize.height);
  }
  const lines = createInterface({ input: process.stdin, crlfDelay: Infinity });
  const commands = lines[Symbol.asyncIterator]();
  async function expectCommand(expected) { assert.equal((await commands.next()).value, expected); }
  console.log('VIEW_READY');
  await expectCommand('baseline');
  await clickRemote();
  console.log('BASELINE_CLICKED');
  await expectCommand('tabs');
  const newTab = preview.contexts()[0].waitForEvent('page');
  await page.evaluate(() => window.open('/background', '_blank'));
  const background = await newTab;
  await background.waitForLoadState('domcontentloaded');
  await page.bringToFront();
  await viewer.mouse.click(canvasBox.x + 250 * canvasBox.width / canvasSize.width, canvasBox.y + 60 * canvasBox.height / canvasSize.height);
  await page.waitForFunction(() => !document.hasFocus() && document.visibilityState === 'visible', null, { timeout: 5000 });
  assert.equal(await background.evaluate(() => document.hasFocus()), false);
  assert.equal(await background.evaluate(() => document.visibilityState), 'hidden');
  console.log('TABS_READY');
  await expectCommand('tabs-check');
  assert.equal(await page.evaluate(() => document.visibilityState), 'visible');
  assert.equal(await background.evaluate(() => document.visibilityState), 'hidden');
  await background.close();
  console.log('TABS_PRESERVED');
  await expectCommand('attempt');
  await clickRemote();
  console.log('ATTEMPTED');
  await expectCommand('capture');
  await page.waitForFunction(() => document.querySelector('#__fusion_browser_action_overlay__')?.shadowRoot?.querySelector('.ring.done'), null, { timeout: 15000 });
  const target = await page.locator('#action').evaluate(element => {
    const rect = element.getBoundingClientRect();
    return { x: screenX + rect.x + rect.width / 2 + (outerWidth - innerWidth) / 2, y: screenY + rect.y + rect.height / 2 + outerHeight - innerHeight };
  });
  // noVNC 画布是实际传输像素：在真实按钮中心附近检查蓝色点击标记，避免只验证 DOM。
  await viewer.waitForFunction(({ x, y }) => {
    const canvas = document.querySelector('#noVNC_container canvas');
    const context = canvas?.getContext('2d');
    if (!context) return false;
    const left = Math.max(0, Math.floor(x - 45)), top = Math.max(0, Math.floor(y - 45));
    const width = Math.min(90, canvas.width - left), height = Math.min(90, canvas.height - top);
    if (width <= 0 || height <= 0) return false;
    const pixels = context.getImageData(left, top, width, height).data;
    let blue = 0;
    for (let row = 0; row < height; row++) for (let col = 0; col < width; col++) {
      const distance = Math.hypot(left + col - x, top + row - y);
      const i = (row * width + col) * 4;
      if (distance > 10 && distance < 32 && pixels[i] < 100 && pixels[i + 1] > 70 && pixels[i + 2] > 180 && pixels[i + 2] > pixels[i + 1] * 1.2) blue++;
    }
    return blue > 8;
  }, target, { timeout: 600 });
  await viewer.screenshot({ path: `${evidence}/agent-novnc-click.png` });
  assert.equal(await page.locator('#action').textContent(), '已点击');
  assert.equal(await page.locator('#unicode').inputValue(), '中文输入🙂');
  console.log('CLICK_CAPTURED');
  await expectCommand('restore');
  await clickRemote();
  console.log('RESTORE_CLICKED');
  await expectCommand('check');
  const deadline = Date.now() + 10000;
  while (preview.isConnected() && Date.now() < deadline) await new Promise(resolve => setTimeout(resolve, 50));
  assert.equal(preview.isConnected(), false);
  assert.equal(await preserved.evaluate(() => window.smokePreserved), 'agent-browser-intact');
  console.log('AGENT_PRESERVED');
} finally {
  await viewer.close().catch(() => {});
  await preserved.close().catch(() => {});
  await preview.close().catch(() => {});
  await agent.close().catch(() => {});
}
