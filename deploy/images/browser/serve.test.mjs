// 回归真实启动脚本的子进程参数；旧脚本未设置 DISPLAY 或固定复用 profile 时失败。
import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";

for (const display of [undefined, ":107"]) {
  test(`headed Chrome 接收 ${display ?? "默认 :99"} 及独立 profile`, () => {
    const probe = `
      import assert from 'node:assert/strict';
      import childProcess from 'node:child_process';
      import fs from 'node:fs';
      import { EventEmitter } from 'node:events';
      import { syncBuiltinESMExports } from 'node:module';
      const calls=[];
      fs.existsSync=(name)=>String(name).startsWith('/tmp/.X11-unix/X');
      childProcess.spawn=(executable,args,options)=>{
        calls.push({executable,args,options});
        const child=new EventEmitter(); child.stderr=new EventEmitter();
        child.exitCode=null;child.signalCode=null;child.kill=()=>{child.exitCode=0;};
        return child;
      };
      syncBuiltinESMExports();
      await import(${JSON.stringify(new URL("./serve.mjs", import.meta.url).href)});
      assert.equal(calls.length,2);
      assert.equal(calls[0].executable,'/usr/bin/Xvfb');
      assert.equal(calls[0].args[0],${JSON.stringify(display ?? ":99")});
      assert.equal(calls[1].options.env?.DISPLAY,${JSON.stringify(display ?? ":99")});
      assert.ok(calls[1].args.includes('--user-data-dir=/private-preview/profile'));
      assert.ok(!calls[1].args.includes('--headless=new'));
    `;
    const env = { ...process.env, FUSION_BROWSER_MODE: "headed", FUSION_BROWSER_EXECUTABLE: "/fake/chrome", FUSION_BROWSER_CONNECTION_FILE: "/fake/connection.json", FUSION_BROWSER_PROFILE: "/private-preview/profile" };
    delete env.DISPLAY;
    delete env.FUSION_BROWSER_VNC_PORT;
    if (display) env.FUSION_BROWSER_DISPLAY = display;
    else delete env.FUSION_BROWSER_DISPLAY;
    const result = spawnSync(process.execPath, ["--input-type=module", "-e", probe], { env, encoding: "utf8" });
    assert.equal(result.status, 0, result.stderr);
  });
}

test("headed 预览传入 FUSION_BROWSER_VNC_PORT 时启动 Xtigervnc 并允许动态调分辨率与只读切换", () => {
  const probe = `
    import assert from 'node:assert/strict';
    import childProcess from 'node:child_process';
    import fs from 'node:fs';
    import { EventEmitter } from 'node:events';
    import { syncBuiltinESMExports } from 'node:module';
    const calls=[];
    fs.existsSync=(name)=>String(name).startsWith('/tmp/.X11-unix/X');
    childProcess.spawn=(executable,args,options)=>{
      calls.push({executable,args,options});
      const child=new EventEmitter(); child.stderr=new EventEmitter();
      child.exitCode=null;child.signalCode=null;child.kill=()=>{child.exitCode=0;};
      return child;
    };
    syncBuiltinESMExports();
    await import(${JSON.stringify(new URL("./serve.mjs", import.meta.url).href)});
    assert.equal(calls.length,2);
    assert.equal(calls[0].executable,'/usr/bin/Xtigervnc');
    const args=calls[0].args;
    assert.equal(args[0],':108');
    assert.equal(args[args.indexOf('-geometry')+1],'1440x900');
    assert.equal(args[args.indexOf('-localhost')+1],'yes');
    assert.equal(args[args.indexOf('-SecurityTypes')+1],'None');
    assert.equal(args[args.indexOf('-rfbport')+1],'15900');
    assert.ok(args.includes('-AcceptSetDesktopSize=1'));
    assert.ok(args.includes('-AllowOverride=AcceptPointerEvents,AcceptKeyEvents,AcceptCutText,AcceptSetDesktopSize'));
    assert.ok(args.includes('-nolisten'));
  `;
  const env = {
    ...process.env,
    FUSION_BROWSER_MODE: "headed",
    FUSION_BROWSER_DISPLAY: ":108",
    FUSION_BROWSER_VNC_PORT: "15900",
    FUSION_BROWSER_EXECUTABLE: "/fake/chrome",
    FUSION_BROWSER_CONNECTION_FILE: "/fake/connection.json",
    FUSION_BROWSER_PROFILE: "/private-preview/profile",
  };
  const result = spawnSync(process.execPath, ["--input-type=module", "-e", probe], { env, encoding: "utf8" });
  assert.equal(result.status, 0, result.stderr);
});

for (const badPort of ["0", "abc", "70000"]) {
  test(`拒绝非法 FUSION_BROWSER_VNC_PORT=${badPort}`, () => {
    const env = {
      ...process.env,
      FUSION_BROWSER_MODE: "headed",
      FUSION_BROWSER_VNC_PORT: badPort,
      FUSION_BROWSER_EXECUTABLE: "/fake/chrome",
      FUSION_BROWSER_CONNECTION_FILE: "/fake/connection.json",
    };
    const result = spawnSync(process.execPath, [new URL("./serve.mjs", import.meta.url).pathname], { env, encoding: "utf8" });
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Browser VNC port must be 1-65535/);
  });
}
