import test from "node:test";
import assert from "node:assert/strict";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { EventEmitter } from "node:events";
import { mkdtempSync, rmSync } from "node:fs";
import {
  buildChangeRootEventMask,
  parseConfigureNotify,
  parseX11Setup,
  startDisplaySync,
  syncChromeBounds,
} from "./display-sync.mjs";

function makeX11SetupReply({ rootWindowId = 0x51a, width = 1440, height = 900 } = {}) {
  const vendorLen = 4;
  const numFormats = 1;
  const screenOff = 40 + vendorLen + 8 * numFormats;
  const total = screenOff + 40;
  const buf = Buffer.alloc(total);
  buf[0] = 1; // Success
  buf.writeUInt16LE((total - 8) / 4, 6);
  buf.writeUInt16LE(vendorLen, 24);
  buf[29] = numFormats;
  buf.writeUInt32LE(rootWindowId, screenOff);
  buf.writeUInt16LE(width, screenOff + 20);
  buf.writeUInt16LE(height, screenOff + 22);
  return buf;
}

function makeConfigureNotify(windowId, width, height, type = 22) {
  const ev = Buffer.alloc(32);
  ev[0] = type;
  ev.writeUInt32LE(windowId >>> 0, 8);
  ev.writeUInt16LE(width, 20);
  ev.writeUInt16LE(height, 22);
  return ev;
}

function makeFakeWebSocketClass(calls, windowState = "maximized") {
  return class FakeWebSocket extends EventTarget {
    constructor(url) {
      super();
      this.url = url;
      queueMicrotask(() => this.dispatchEvent(new Event("open")));
    }
    send(raw) {
      const msg = JSON.parse(raw);
      calls.push({ url: this.url, method: msg.method, params: msg.params });
      let result = {};
      if (msg.method === "Target.getTargets") {
        result = {
          targetInfos: [
            { targetId: "worker-1", type: "worker" },
            { targetId: "page-1", type: "page" },
            { targetId: "page-2", type: "page" },
          ],
        };
      } else if (msg.method === "Browser.getWindowForTarget") {
        // page-1 与 page-2 共用同一个窗口 ID，应去重只更新一次。
        result = { windowId: 42, bounds: { windowState } };
      }
      queueMicrotask(() => {
        this.dispatchEvent(new MessageEvent("message", { data: JSON.stringify({ id: msg.id, result }) }));
      });
    }
    close() {
      this.dispatchEvent(new Event("close"));
    }
  };
}

test("解析 X11 setup 与 ConfigureNotify 并忽略无关事件", () => {
  const reply = makeX11SetupReply({ rootWindowId: 0x1234, width: 1440, height: 900 });
  assert.equal(parseX11Setup(reply.subarray(0, 12)), null);
  assert.deepEqual(parseX11Setup(reply), {
    rootWindowId: 0x1234,
    width: 1440,
    height: 900,
    bytesRead: reply.length,
  });

  const maskReq = buildChangeRootEventMask(0x1234);
  assert.equal(maskReq.length, 16);
  assert.equal(maskReq[0], 2);
  assert.equal(maskReq.readUInt32LE(4), 0x1234);
  assert.equal(maskReq.readUInt32LE(8), 0x00000800);
  assert.equal(maskReq.readUInt32LE(12), 0x00020000);

  assert.deepEqual(parseConfigureNotify(makeConfigureNotify(0x1234, 600, 900), 0x1234), { width: 600, height: 900 });
  assert.equal(parseConfigureNotify(makeConfigureNotify(0x9999, 600, 900), 0x1234), null);
  assert.equal(parseConfigureNotify(makeConfigureNotify(0x1234, 600, 900, 18), 0x1234), null);
});

test("syncChromeBounds 先退出 maximized 再设置全屏边界并去重窗口", async () => {
  const calls = [];
  await syncChromeBounds("ws://127.0.0.1:9222/devtools/browser/test", 640, 960, {
    WebSocketImpl: makeFakeWebSocketClass(calls, "maximized"),
  });
  const setCalls = calls.filter((c) => c.method === "Browser.setWindowBounds");
  assert.deepEqual(setCalls.map((c) => c.params), [
    { windowId: 42, bounds: { windowState: "normal" } },
    { windowId: 42, bounds: { left: 0, top: 0, width: 640, height: 960, windowState: "normal" } },
  ]);
  await assert.rejects(
    syncChromeBounds("ws://evil.test:9222/devtools/browser/test", 640, 960, {
      WebSocketImpl: makeFakeWebSocketClass([]),
    }),
  );
});

test("startDisplaySync 经 X11 socket 监听 resize 并防抖同步最终尺寸", async () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), "x11-sync-"));
  const socketPath = path.join(dir, "X100");
  const serverEvents = new EventEmitter();
  let clientConn;
  const server = net.createServer((conn) => {
    clientConn = conn;
    let sawSetup = false;
    conn.on("data", () => {
      if (!sawSetup) {
        sawSetup = true;
        conn.write(makeX11SetupReply({ rootWindowId: 0x51a, width: 1440, height: 900 }));
        return;
      }
      serverEvents.emit("subscribed");
    });
  });
  await new Promise((resolve) => server.listen(socketPath, resolve));

  const calls = [];
  let sync;
  try {
    const subscribed = new Promise((resolve) => serverEvents.once("subscribed", resolve));
    sync = startDisplaySync({
      display: ":100",
      socketPath,
      wsEndpoint: "ws://127.0.0.1:9222/devtools/browser/test",
      debounceMs: 25,
      initialSize: { width: 1440, height: 900 },
      WebSocketImpl: makeFakeWebSocketClass(calls, "normal"),
    });
    await subscribed;
    // 连续触发多次大小变化与无关事件，防抖后只应应用最终根窗口尺寸。
    clientConn.write(makeConfigureNotify(0x9999, 100, 100));
    clientConn.write(makeConfigureNotify(0x51a, 800, 900));
    clientConn.write(makeConfigureNotify(0x51a, 540, 860));

    const deadline = Date.now() + 2000;
    while (Date.now() < deadline) {
      if (calls.some((c) => c.method === "Browser.setWindowBounds" && c.params.bounds.width === 540)) break;
      await new Promise((r) => setTimeout(r, 10));
    }
    const setCalls = calls.filter((c) => c.method === "Browser.setWindowBounds").map((c) => c.params.bounds);
    assert.deepEqual(setCalls, [{ left: 0, top: 0, width: 540, height: 860, windowState: "normal" }]);
  } finally {
    sync?.stop();
    clientConn?.destroy();
    await new Promise((resolve) => server.close(resolve));
    rmSync(dir, { recursive: true, force: true });
  }
});
