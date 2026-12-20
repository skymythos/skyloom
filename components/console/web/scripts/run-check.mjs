import { spawn } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const tscBin = path.join(
  webRoot,
  "node_modules",
  ".bin",
  process.platform === "win32" ? "tsc.cmd" : "tsc",
);

const tasks = [
  { name: "check-i18n", cmd: process.execPath, args: ["scripts/check-i18n.mjs"] },
  { name: "check-ui-lint", cmd: process.execPath, args: ["scripts/check-ui-lint.mjs"] },
  { name: "tsc", cmd: tscBin, args: ["-b", "--pretty", "false"] },
];

function runTask(task) {
  return new Promise((resolve) => {
    const child = spawn(task.cmd, task.args, {
      cwd: webRoot,
      stdio: ["ignore", "pipe", "pipe"],
    });
    const out = [];
    const err = [];
    child.stdout.on("data", (chunk) => out.push(chunk));
    child.stderr.on("data", (chunk) => err.push(chunk));
    child.on("error", (error) => {
      resolve({
        name: task.name,
        code: 127,
        stdout: Buffer.concat(out).toString("utf8"),
        stderr: `${Buffer.concat(err).toString("utf8")}${error.message}\n`,
      });
    });
    child.on("close", (code) => {
      resolve({
        name: task.name,
        code: code ?? 1,
        stdout: Buffer.concat(out).toString("utf8"),
        stderr: Buffer.concat(err).toString("utf8"),
      });
    });
  });
}

const results = await Promise.all(tasks.map(runTask));
let failed = 0;
for (const res of results) {
  if (res.stdout) process.stdout.write(res.stdout);
  if (res.stderr) process.stderr.write(res.stderr);
  if (res.code !== 0) failed = res.code;
}
process.exit(failed);
