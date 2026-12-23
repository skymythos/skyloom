import net from "node:net";

/** 解析 X11 建连响应，返回根窗口 ID、当前屏幕宽高和已消费字节数。 */
export function parseX11Setup(buffer) {
  if (buffer.length < 8) return null;
  const status = buffer[0];
  const total = 8 + buffer.readUInt16LE(6) * 4;
  if (buffer.length < total) return null;
  if (status !== 1) {
    const reason = buffer.subarray(8, Math.min(total, 8 + buffer[1])).toString("utf8");
    throw new Error(`X11 connection rejected (${status}): ${reason || "unknown"}`);
  }
  const vendorLen = buffer.readUInt16LE(24);
  const numFormats = buffer[29];
  const screenOff = 40 + ((vendorLen + 3) & ~3) + 8 * numFormats;
  if (screenOff + 24 > total) throw new Error("X11 setup reply truncated");
  return {
    rootWindowId: buffer.readUInt32LE(screenOff),
    width: buffer.readUInt16LE(screenOff + 20),
    height: buffer.readUInt16LE(screenOff + 22),
    bytesRead: total,
  };
}

/** 构造订阅根窗口 StructureNotifyMask 的 ChangeWindowAttributes 请求。 */
export function buildChangeRootEventMask(rootWindowId) {
  const req = Buffer.alloc(16);
  req[0] = 2; // ChangeWindowAttributes
  req.writeUInt16LE(4, 2);
  req.writeUInt32LE(rootWindowId >>> 0, 4);
  req.writeUInt32LE(0x00000800, 8); // CWEventMask
  req.writeUInt32LE(0x00020000, 12); // StructureNotifyMask
  return req;
}

/** 解析 32 字节 X11 事件；仅当根窗口发生 ConfigureNotify 时返回新宽高。 */
export function parseConfigureNotify(event32, rootWindowId) {
  if (event32.length < 32 || (event32[0] & 0x7f) !== 22) return null;
  if (event32.readUInt32LE(8) !== (rootWindowId >>> 0)) return null;
  const width = event32.readUInt16LE(20);
  const height = event32.readUInt16LE(22);
  if (width <= 0 || height <= 0) return null;
  return { width, height };
}

function createCDPClient(wsEndpoint, WebSocketImpl, timeoutMs) {
  const url = new URL(wsEndpoint);
  if (url.protocol !== "ws:" || url.hostname !== "127.0.0.1") {
    throw new Error(`Unsupported CDP endpoint: ${wsEndpoint}`);
  }
  const ws = new WebSocketImpl(wsEndpoint);
  let nextId = 0;
  const pending = new Map();
  let opened = false;
  let closed = false;

  const failAll = (err) => {
    for (const entry of pending.values()) entry.reject(err);
    pending.clear();
  };

  const timer = setTimeout(() => {
    failAll(new Error(`CDP sync timed out after ${timeoutMs}ms`));
    try { ws.close(); } catch { /* ignore */ }
  }, timeoutMs);

  const ready = new Promise((resolve, reject) => {
    ws.addEventListener("open", () => { opened = true; resolve(); });
    ws.addEventListener("error", () => {
      const err = new Error("CDP WebSocket error");
      failAll(err);
      if (!opened) reject(err);
    });
    ws.addEventListener("close", () => {
      closed = true;
      failAll(new Error("CDP WebSocket closed"));
      if (!opened) reject(new Error("CDP WebSocket closed before open"));
    });
    ws.addEventListener("message", (event) => {
      let msg;
      try { msg = JSON.parse(String(event.data)); } catch { return; }
      const entry = pending.get(msg.id);
      if (!entry) return;
      pending.delete(msg.id);
      if (msg.error) entry.reject(new Error(`CDP error ${msg.error.code}: ${msg.error.message || ""}`));
      else entry.resolve(msg.result ?? {});
    });
  });

  const call = (method, params = {}) => new Promise((resolve, reject) => {
    if (closed) return reject(new Error("CDP WebSocket already closed"));
    const id = ++nextId;
    pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });

  const close = () => {
    clearTimeout(timer);
    failAll(new Error("CDP client closed"));
    try { ws.close(); } catch { /* ignore */ }
  };

  return { ready, call, close };
}

/** 经本地 CDP 将全部 Chrome 窗口调整到 (0, 0, width, height)。 */
export async function syncChromeBounds(wsEndpoint, width, height, { WebSocketImpl = globalThis.WebSocket, timeoutMs = 5000 } = {}) {
  if (!Number.isInteger(width) || !Number.isInteger(height) || width <= 0 || height <= 0) {
    throw new Error(`Invalid bounds size: ${width}x${height}`);
  }
  const client = createCDPClient(wsEndpoint, WebSocketImpl, timeoutMs);
  try {
    await client.ready;
    const { targetInfos = [] } = await client.call("Target.getTargets");
    const windows = new Map();
    for (const target of targetInfos) {
      if (target?.type !== "page" || !target.targetId) continue;
      try {
        const info = await client.call("Browser.getWindowForTarget", { targetId: target.targetId });
        if (info?.windowId !== undefined && !windows.has(info.windowId)) {
          windows.set(info.windowId, info.bounds);
        }
      } catch {
        // 单个瞬态页面退出不阻塞其余窗口同步。
      }
    }
    for (const [windowId, bounds] of windows.entries()) {
      if (bounds?.windowState && bounds.windowState !== "normal") {
        await client.call("Browser.setWindowBounds", { windowId, bounds: { windowState: "normal" } });
      }
      await client.call("Browser.setWindowBounds", {
        windowId,
        bounds: { left: 0, top: 0, width, height, windowState: "normal" },
      });
    }
  } finally {
    client.close();
  }
}

/** 监听本地 X11 根窗口 ConfigureNotify，防抖并串行同步 Chrome 窗口边界。 */
export function startDisplaySync({
  display,
  wsEndpoint,
  socketPath,
  debounceMs = 40,
  initialSize,
  onError = (err) => console.error("Browser display sync failed:", err?.message ?? err),
  WebSocketImpl = globalThis.WebSocket,
}) {
  const path = socketPath ?? `/tmp/.X11-unix/X${String(display).slice(1)}`;
  const socket = net.createConnection(path);
  let buffer = Buffer.alloc(0);
  let rootWindowId;
  let timer;
  let running = false;
  let pendingSize;
  let appliedSize = initialSize ? { ...initialSize } : undefined;
  let stopped = false;

  const flush = async () => {
    if (stopped || running || !pendingSize) return;
    running = true;
    try {
      while (!stopped && pendingSize) {
        const target = pendingSize;
        pendingSize = undefined;
        if (appliedSize && appliedSize.width === target.width && appliedSize.height === target.height) continue;
        await syncChromeBounds(wsEndpoint, target.width, target.height, { WebSocketImpl });
        appliedSize = target;
      }
    } catch (err) {
      if (!stopped) onError(err);
    } finally {
      running = false;
      if (!stopped && pendingSize) void flush();
    }
  };

  const schedule = (size) => {
    if (stopped) return;
    pendingSize = size;
    clearTimeout(timer);
    timer = setTimeout(() => { void flush(); }, debounceMs);
  };

  socket.on("connect", () => {
    const setup = Buffer.alloc(12);
    setup[0] = 0x6c; // little-endian
    setup.writeUInt16LE(11, 2);
    socket.write(setup);
  });

  socket.on("data", (chunk) => {
    if (stopped) return;
    buffer = Buffer.concat([buffer, chunk]);
    if (rootWindowId === undefined) {
      let info;
      try { info = parseX11Setup(buffer); } catch (err) { onError(err); socket.destroy(); return; }
      if (!info) return;
      rootWindowId = info.rootWindowId;
      buffer = buffer.subarray(info.bytesRead);
      socket.write(buildChangeRootEventMask(rootWindowId));
      if (!appliedSize || appliedSize.width !== info.width || appliedSize.height !== info.height) {
        schedule({ width: info.width, height: info.height });
      }
    }
    while (rootWindowId !== undefined && buffer.length >= 32) {
      const ev = buffer.subarray(0, 32);
      buffer = buffer.subarray(32);
      const size = parseConfigureNotify(ev, rootWindowId);
      if (size) schedule(size);
    }
  });

  socket.on("error", (err) => { if (!stopped) onError(err); });

  return {
    stop() {
      stopped = true;
      clearTimeout(timer);
      socket.destroy();
    },
  };
}
