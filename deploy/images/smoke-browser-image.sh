#!/usr/bin/env sh
# 离线验证镜像预装浏览器的首次启动、真实渲染、停止与重启。
set -eu
if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo "usage: $0 <runtime-image> [verified-browser-archive.zip]" >&2
  exit 2
fi
image=$1
archive=
if [ "$#" -eq 2 ]; then
  if [ ! -f "$2" ]; then
    echo "browser archive not found: $2" >&2
    exit 2
  fi
  archive=$(CDPATH= cd -- "$(dirname -- "$2")" && pwd)/$(basename -- "$2")
fi
set -- --rm --init --network none --user 10001:10001 --read-only \
  --cap-drop ALL --security-opt no-new-privileges --cpus 2 --memory 3072m --pids-limit 512 \
  --tmpfs /tmp:rw,exec,mode=1777 --tmpfs /home/fusion:rw,exec,uid=10001,gid=10001,mode=0700
if [ -n "$archive" ]; then
  set -- "$@" -e FUSION_BROWSER_ARCHIVE_MODE=legacy \
    --mount "type=bind,source=$archive,target=/browser.zip,readonly"
fi
set -- "$@" --entrypoint sh "$image" -ceu
docker run "$@" '
  feature_root=$FUSION_RUNTIME_FEATURE_ROOT
  image_bundle=/opt/fusion/browser/browsers
  legacy_archive=false
  if [ "${FUSION_BROWSER_ARCHIVE_MODE:-}" = legacy ]; then
    test -f /browser.zip
    legacy_archive=true
    mkdir -p "$feature_root"
    cp /browser.zip "$feature_root/download.zip.part"
  else
    node --input-type=module -e '\''
      import assert from "node:assert/strict";
      import { accessSync, constants, existsSync, readFileSync } from "node:fs";
      const root = "/opt/fusion/browser/browsers";
      const manifest = JSON.parse(readFileSync("/opt/fusion/browser/browser-manifest.json", "utf8"));
      const receipt = JSON.parse(readFileSync(root + "/installed.json", "utf8"));
      const architecture = process.arch === "x64" ? "amd64" : process.arch;
      const platform = manifest.platforms[architecture];
      assert.ok(platform, "image architecture is not in the browser manifest");
      assert.equal(receipt.version, manifest.version);
      assert.equal(receipt.sha256, platform.sha256);
      accessSync(root + "/cache/" + platform.directory + "/chrome", constants.R_OK | constants.X_OK);
      assert.equal(existsSync(process.env.FUSION_RUNTIME_FEATURE_ROOT + "/cache"), false);
      assert.equal(existsSync(process.env.FUSION_RUNTIME_FEATURE_ROOT + "/download.zip.part"), false);
      assert.equal(existsSync("/home/fusion/.cache"), false);
    '\''
  fi
  start_browser() {
    /app/fusion-harness browser serve >/tmp/browser-serve.log 2>&1 &
    browser_pid=$!
    node --input-type=module -e '\''
      import { readFile } from "node:fs/promises";
      const deadline = Date.now() + 30000;
      while (Date.now() < deadline) {
        let value;
        try { value = JSON.parse(await readFile(process.env.FUSION_RUNTIME_FEATURE_ROOT + "/state.json", "utf8")); } catch {}
        if (value?.status.state === "running") process.exit(0);
        if (value?.status.state === "failed") throw new Error(value.status.errorCode);
        await new Promise(resolve => setTimeout(resolve, 100));
      }
      throw new Error("browser startup timeout");
    '\'' || { cat /tmp/browser-serve.log; exit 1; }
  }
  stop_browser() {
    kill -TERM "$browser_pid"
    wait "$browser_pid"
    test ! -e "$feature_root/connection.json"
    node --input-type=module -e '\''
      import { readlink, readdir, readFile } from "node:fs/promises";
      const roots = ["/opt/fusion/browser/browsers/cache/", process.env.FUSION_RUNTIME_FEATURE_ROOT + "/cache/"];
      const deadline = Date.now() + 3000;
      while (true) {
        const live = [];
        for (const pid of (await readdir("/proc")).filter(name => /^\d+$/.test(name))) {
          try {
            const executable = await readlink(`/proc/${pid}/exe`);
            const command = (await readFile(`/proc/${pid}/comm`, "utf8")).trim().toLowerCase();
            if (roots.some(root => executable.startsWith(root)) || /^(chrome|chromium|xvfb)(-|$)/.test(command)) live.push(pid);
          } catch {}
        }
        if (!live.length) break;
        if (Date.now() >= deadline) throw new Error("browser processes leaked after stop: " + live.join(","));
        await new Promise(resolve => setTimeout(resolve, 50));
      }
    '\''
  }
  trap '\''kill -TERM "${browser_pid:-}" 2>/dev/null || true; wait "${browser_pid:-}" 2>/dev/null || true'\'' EXIT
  start_browser
  node /opt/fusion/browser/smoke.mjs
  stop_browser
  if [ "$legacy_archive" = true ]; then
    test -f "$feature_root/installed.json"
    test ! -f "$feature_root/download.zip.part"
  else
    test -f "$image_bundle/installed.json"
    test ! -e "$feature_root/cache"
    test ! -e "$feature_root/download.zip.part"
    test ! -e "$feature_root/installed.json"
  fi
  start_browser
  node /opt/fusion/browser/smoke.mjs
  stop_browser
  if [ "$legacy_archive" = true ]; then
    test ! -f "$feature_root/download.zip.part"
    echo "legacy browser: offline installation, cached restart and rendering passed"
  else
    test -f "$image_bundle/installed.json"
    test ! -e "$feature_root/cache"
    test ! -e "$feature_root/download.zip.part"
    echo "preinstalled browser rendering smoke passed"
  fi
'
