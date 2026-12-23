#!/usr/bin/env sh
# 浏览器随镜像预装但默认关闭；API 调用不得下载或启动进程。
set -eu
[ "$#" -eq 1 ] || { echo "usage: $0 <runtime-image>" >&2; exit 2; }
docker run --rm --network none --user 10001:10001 --read-only \
  --cap-drop ALL --security-opt no-new-privileges --cpus 1 --memory 512m --pids-limit 128 \
  --tmpfs /tmp:rw,exec,mode=1777 --tmpfs /home/fusion:rw,uid=10001,gid=10001,mode=0700 \
  --entrypoint node "$1" --input-type=module -e '
    import assert from "node:assert/strict";
    import { accessSync, constants, existsSync, readFileSync, readdirSync } from "node:fs";
    const { chromium } = await import(process.env.FUSION_PLAYWRIGHT_MODULE);
    const featureRoot = process.env.FUSION_RUNTIME_FEATURE_ROOT;
    const bundleRoot = "/opt/fusion/browser/browsers";
    const manifest = JSON.parse(readFileSync("/opt/fusion/browser/browser-manifest.json", "utf8"));
    const receipt = JSON.parse(readFileSync(bundleRoot + "/installed.json", "utf8"));
    const architecture = process.arch === "x64" ? "amd64" : process.arch;
    const platform = manifest.platforms[architecture];
    assert.ok(platform, "image architecture is not in the browser manifest");
    assert.equal(receipt.version, manifest.version);
    assert.equal(receipt.sha256, platform.sha256);
    accessSync(bundleRoot + "/cache/" + platform.directory + "/chrome", constants.R_OK | constants.X_OK);
    assert.equal(existsSync(featureRoot + "/cache"), false);
    assert.equal(existsSync(featureRoot + "/download.zip.part"), false);
    assert.equal(existsSync("/home/fusion/.cache"), false);
    assert.equal(existsSync(featureRoot + "/connection.json"), false);
    function assertNoBrowserProcess() {
      for (const pid of readdirSync("/proc").filter(name => /^\d+$/.test(name))) {
        try {
          const command = readFileSync(`/proc/${pid}/comm`, "utf8").trim().toLowerCase();
          assert.ok(!/^(chrome|chromium|xvfb)(-|$)/.test(command), "unexpected browser process " + pid);
        } catch (error) {
          if (error.code === "ENOENT" || error.code === "EACCES") continue;
          throw error;
        }
      }
    }
    assertNoBrowserProcess();
    await assert.rejects(chromium.launch(), /尚未运行/);
    assert.equal(existsSync(featureRoot + "/cache"), false);
    assert.equal(existsSync(featureRoot + "/download.zip.part"), false);
    assert.equal(existsSync(featureRoot + "/connection.json"), false);
    assert.equal(existsSync("/home/fusion/.cache"), false);
    assertNoBrowserProcess();
    console.log("browser base: bundled; disabled by default; no download or browser process required");
  '
docker run --rm --network none --user 10001:10001 --read-only --entrypoint /app/fusion-harness "$1" browser serve --help >/dev/null
