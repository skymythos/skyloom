import { spawn } from "node:child_process";
import { readFileSync, rmSync, existsSync } from "node:fs";
import { writeFile, rename } from "node:fs/promises";
import { startDisplaySync } from "./display-sync.mjs";

const executablePath = process.env.FUSION_BROWSER_EXECUTABLE;
const connectionFile = process.env.FUSION_BROWSER_CONNECTION_FILE;
const mode = process.env.FUSION_BROWSER_MODE === "headed" ? "headed" : "headless";
const display = process.env.FUSION_BROWSER_DISPLAY ?? ":99";
const screen = process.env.FUSION_BROWSER_SCREEN ?? "1440x900x24";
const profile = process.env.FUSION_BROWSER_PROFILE ?? "/tmp/chromium-profile";
const vncPortRaw = process.env.FUSION_BROWSER_VNC_PORT ?? "";
if (!executablePath || !connectionFile) throw new Error("Browser paths are required");
if (!/^:\d+$/.test(display)) throw new Error("Browser display must look like :99");
const screenMatch = /^(\d+)x(\d+)x(\d+)$/.exec(screen);
if (!screenMatch) throw new Error("Browser screen must look like 1440x900x24");
let vncPort = "";
if (vncPortRaw !== "") {
  if (!/^\d+$/.test(vncPortRaw) || Number(vncPortRaw) < 1 || Number(vncPortRaw) > 65535) {
    throw new Error("Browser VNC port must be 1-65535");
  }
  vncPort = vncPortRaw;
}
const windowSize = `${screenMatch[1]},${screenMatch[2]}`;

// 有头模式必须先有虚拟显示；Xvfb/Xtigervnc 与浏览器属于同一个受监督进程组，
// 浏览器退出或 Ctrl-C 时一并终止；整个进程树由 Sandbox 生命周期回收。
let displayProcess;
let displaySync;
function stopDisplay() {
  displaySync?.stop();
  displaySync = undefined;
  if (displayProcess && displayProcess.exitCode === null && displayProcess.signalCode === null) {
    displayProcess.kill("SIGTERM");
  }
  displayProcess = undefined;
}
process.on("exit", stopDisplay);

function displayNumber() {
  return display.slice(1);
}

// /tmp 是沙箱 tmpfs，可能保留上次进程被强杀后的锁与 socket；只清理没有活主进程的遗留物。
function clearStaleDisplay() {
  const lock = `/tmp/.X${displayNumber()}-lock`;
  const socket = `/tmp/.X11-unix/X${displayNumber()}`;
  if (existsSync(lock)) {
    let owner = 0;
    try {
      owner = Number(readFileSync(lock, "utf8").trim());
    } catch {
      owner = 0;
    }
    if (owner > 0) {
      try {
        process.kill(owner, 0);
        throw new Error(`虚拟显示 ${display} 已被进程 ${owner} 占用`);
      } catch (error) {
        if (error.code !== "ESRCH") throw error;
      }
    }
    rmSync(lock, { force: true });
  }
  rmSync(socket, { force: true });
}

async function startDisplay() {
  clearStaleDisplay();
  const displayCommand = vncPort ? "/usr/bin/Xtigervnc" : "/usr/bin/Xvfb";
  const displayArgs = vncPort
    ? [
        display,
        "-geometry", `${screenMatch[1]}x${screenMatch[2]}`,
        "-depth", screenMatch[3],
        "-localhost", "yes",
        "-SecurityTypes", "None",
        "-rfbport", vncPort,
        "-AlwaysShared=1",
        "-AcceptSetDesktopSize=1",
        "-AcceptPointerEvents=1",
        "-AcceptKeyEvents=1",
        "-AcceptCutText=1",
        "-SendCutText=1",
        "-AllowOverride=AcceptPointerEvents,AcceptKeyEvents,AcceptCutText,AcceptSetDesktopSize",
        "-nolisten", "tcp",
      ]
    : [display, "-screen", "0", screen, "-nolisten", "tcp"];
  displayProcess = spawn(displayCommand, displayArgs, {
    detached: false,
    stdio: ["ignore", "ignore", "pipe"],
  });
  let output = "";
  displayProcess.stderr.on("data", (chunk) => {
    output = (output + chunk.toString()).slice(-4096);
  });
  const socket = `/tmp/.X11-unix/X${displayNumber()}`;
  const deadline = Date.now() + 5000;
  while (Date.now() < deadline) {
    if (displayProcess.exitCode !== null) {
      throw new Error(`虚拟显示启动失败：${output.trim() || `Xvfb exited ${displayProcess.exitCode}`}`);
    }
    if (existsSync(socket)) return;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  stopDisplay();
  throw new Error("虚拟显示未在 5 秒内就绪");
}

if (mode === "headed") {
  try {
    await startDisplay();
  } catch (error) {
    console.error("Optional browser display failed:", error.message);
    process.exit(1);
  }
}

// The Sandbox is the execution boundary. Chrome runs directly in its existing
// container namespace and filesystem view; the browser service is not a second sandbox.
const browserArguments = mode === "headed"
  ? ["--window-size=" + windowSize, "--window-position=0,0"]
  : ["--headless=new"];
browserArguments.push("--no-sandbox", "--disable-dev-shm-usage", "--no-first-run",
  "--no-default-browser-check", "--disable-background-networking", "--disable-extensions",
  "--disable-breakpad", "--disable-crash-reporter", "--remote-debugging-address=127.0.0.1",
  "--remote-debugging-port=0", "--user-data-dir=" + profile, "about:blank");
const browser = spawn(executablePath, browserArguments, { env: { ...process.env, ...(mode === "headed" ? { DISPLAY: display } : {}) }, detached: false, stdio: ["ignore", "ignore", "pipe"] });
let output = "";
let published = false;
browser.stderr.on("data", (chunk) => {
  output = (output + chunk.toString()).slice(-8192);
  const match = output.match(/DevTools listening on (ws:\/\/127\.0\.0\.1:\d+\/devtools\/browser\/[A-Za-z0-9-]+)/);
  if (!match || published) return;
  published = true;
  void publish(match[1]).catch(() => { browser.kill("SIGKILL"); process.exitCode = 1; });
});
browser.on("error", (error) => { console.error("Optional browser launcher failed:", error.message); process.exitCode = 1; });
// 生产路径由 Go 进程组回收；单独手动运行时收到 SIGINT/SIGTERM 也要先停浏览器再回收 Xvfb。
for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => {
    browser.kill("SIGTERM");
    stopDisplay();
  });
}
browser.on("exit", (code) => {
  stopDisplay();
  // 尚未接收网页内容的启动诊断只写本地日志，不进入状态 API。
  if (!published) console.error("Optional browser startup failed:", output.trim());
  process.exitCode = code || 1;
});
async function publish(wsEndpoint) {
  const temporary = `${connectionFile}.tmp-${process.pid}`;
  await writeFile(temporary, JSON.stringify({ wsEndpoint }), { mode: 0o600 });
  await rename(temporary, connectionFile);
  process.stdout.write("FUSION_BROWSER_READY\n");
  if (mode === "headed" && vncPort) {
    displaySync = startDisplaySync({
      display,
      wsEndpoint,
      initialSize: { width: Number(screenMatch[1]), height: Number(screenMatch[2]) },
    });
  }
}
