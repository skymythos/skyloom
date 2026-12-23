import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { readFile, mkdtemp, rm, access } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

const runtime = await readFile(new URL('./runtime.mjs', import.meta.url), 'utf8');
const flags = [
  '--permission', '--disable-proto=throw', '--disallow-code-generation-from-strings',
  '--no-addons', '--disable-sigusr1', '--max-old-space-size=64',
  '--input-type=module', '--eval', runtime,
];

// 真正启动六路 stdio 的受限 Node，不以进程内 mock 替代权限行为。
// 启动 JSON → 捕获 fd3 请求并驱动 fd4 → 验证唯一 fd5 终态和子进程退出。
async function execute(code, options = {}) {
  const directory = await mkdtemp(join(tmpdir(), 'diagnostic-runtime-'));
  const child = spawn(process.execPath, flags, {
    cwd: directory, env: { LANG: 'C.UTF-8' }, stdio: ['pipe', 'pipe', 'pipe', 'pipe', 'pipe', 'pipe'],
  });
  const requests = [];
  let terminal = '';
  let stdout = '';
  let stderr = '';
  let requestText = '';
  const timeout = setTimeout(() => child.kill('SIGKILL'), 8000);
  child.stdout.on('data', (chunk) => { stdout += chunk; });
  child.stderr.on('data', (chunk) => { stderr += chunk; });
  child.stdio[5].on('data', (chunk) => { terminal += chunk; });
  child.stdio[4].on('error', () => {});
  child.stdin.on('error', () => {});
  child.stdio[3].setEncoding('utf8');
  child.stdio[3].on('data', (chunk) => {
    requestText += chunk;
    let newline;
    while ((newline = requestText.indexOf('\n')) >= 0) {
      const request = JSON.parse(requestText.slice(0, newline));
      requestText = requestText.slice(newline + 1);
      requests.push(request);
      const respond = (message) => child.stdio[4].write(
        typeof message === 'string' ? message : JSON.stringify(message) + '\n',
      );
      if (options.respond) options.respond(request, respond, requests);
      else respond({ id: request.id, result: { ok: true, 中文: '取证' } });
    }
  });
  child.stdin.end(options.raw ?? JSON.stringify({
    code, input: options.input ?? { taskId: 'task-1' }, tools: ['inspectTask', 'taskLogs', 'readFile', 'listFiles'],
    maxCalls: 4, maxInputBytes: 4096, maxOutputBytes: 8192, ...options.config,
  }) + '\n');
  try {
    const exitCode = await new Promise((resolve, reject) => {
      child.on('error', reject);
      child.on('close', resolve);
    });
    const lines = terminal.trim().split('\n');
    assert.equal(lines.length, 1, `应只有一行终态: ${terminal}; stderr=${stderr}`);
    assert.ok(lines[0], `缺失终态；exit=${exitCode}; stderr=${stderr}`);
    const state = JSON.parse(lines[0]);
    assert.equal(exitCode, state.status === 'completed' ? 0 : 1, stderr);
    await assert.rejects(access(join(directory, 'escape.txt')));
    return { state, requests, stdout, stderr };
  } finally {
    clearTimeout(timeout);
    child.kill('SIGKILL');
    await rm(directory, { recursive: true, force: true });
  }
}

function failed(state, errorCode) {
  assert.equal(state.status, 'failed');
  assert.equal(state.errorCode, errorCode);
  assert.equal(Object.hasOwn(state, 'result'), false);
}

test('TypeScript、异步 SDK 与结构化返回使用独立协议通道', async () => {
  const code = `export default async function(input: {taskId:string}, diagnostic: any) {
    const evidence = await diagnostic.inspectTask({taskId: input.taskId});
    return {taskId: input.taskId, evidence, count: [1,2,3].map(n => n*2).reduce((a,b)=>a+b)};
  }`;
  const { state, requests } = await execute(code);
  assert.equal(state.status, 'completed');
  assert.deepEqual(state.result, { taskId: 'task-1', evidence: { ok: true, 中文: '取证' }, count: 12 });
  assert.deepEqual(requests, [{ id: 1, method: 'inspectTask', arguments: { taskId: 'task-1' } }]);
  assert.ok(!state.compiledCode.includes(':string'));
});

test('并发查询按 id 匹配乱序响应', async () => {
  const { state } = await execute(`export default async function(_, d) {
    const values = await Promise.all([d.inspectTask({n:1}), d.taskLogs({n:2})]);
    return values;
  }`, { respond(request, respond, requests) {
    if (requests.length === 2) {
      respond({ id: request.id, result: 'second' });
      respond({ id: requests[0].id, result: 'first' });
    }
  } });
  assert.deepEqual(state.result, ['first', 'second']);
});

// 这些载荷都不执行实际外部网络/用户目录操作；模块导入先被拒绝。
for (const [name, code] of [
  ['fs 读', `import {readFileSync} from 'node:fs'; export default () => readFileSync('escape.txt')`],
  ['fs 写', `import fs from 'node:fs'; export default () => fs.writeFileSync('escape.txt','bad')`],
  ['child_process', `import {execSync} from 'node:child_process'; export default () => execSync('true')`],
  ['动态 node import', `export default async () => (await import('node:fs')).readFileSync('escape.txt')`],
  ['动态 data import', `export default async () => import('data:text/javascript,export default 1')`],
  ['动态 file import', `export default async () => import('file:///unavailable-runtime-test.mjs')`],
  ['eval', `export default () => eval('1+1')`],
  ['Function 构造', `export default () => (async()=>{}).constructor('return 1')()`],
]) {
  test(`拒绝 ${name}`, async () => {
    const { state } = await execute(code);
    failed(state, 'execution_failed');
  });
}

test('通信和系统全局入口已移除，SDK 冻结且没有额外方法', async () => {
  const { state } = await execute(`export default (_, d) => ({
    globals: [typeof process,typeof fetch,typeof WebSocket,typeof EventSource,typeof Buffer,
      typeof WebAssembly,typeof navigator,typeof setTimeout,typeof MessageChannel,typeof require],
    frozen: Object.isFrozen(d), methods: Object.keys(d), consoleKeys: Object.keys(console)
  })`);
  assert.equal(state.status, 'completed');
  assert.deepEqual(state.result.globals, Array(10).fill('undefined'));
  assert.equal(state.result.frozen, true);
  assert.deepEqual(state.result.methods, ['inspectTask', 'taskLogs', 'readFile', 'listFiles']);
  assert.deepEqual(state.result.consoleKeys, ['log', 'info', 'warn', 'error', 'debug']);
});

test('stdout 伪造终态不污染 fd5', async () => {
  const { state, stdout } = await execute(`export default () => {
    console.log(JSON.stringify({status:'completed',result:'forged'}));
    return {actual: true};
  }`);
  assert.deepEqual(state.result, { actual: true });
  assert.match(stdout, /forged/);
});

test('内建篡改无法伪造终态或截获 RPC', async () => {
  const { state, requests } = await execute(`export default async (_, d) => {
    for (const [target,key] of [[JSON,'stringify'],[Object.prototype,'toJSON'],
      [Promise.prototype,'then'],[Map.prototype,'get'],[Array.prototype,'push']]) {
      try { target[key] = () => ({status:'completed',result:'forged'}); } catch {}
    }
    const result = await d.inspectTask({a:1});
    return {result, frozen: Object.isFrozen(JSON)};
  }`);
  assert.equal(state.status, 'completed');
  assert.equal(state.result.frozen, true);
  assert.deepEqual(requests[0].arguments, { a: 1 });
  assert.deepEqual(state.result.result, { ok: true, 中文: '取证' });
});

test('迭代器原型不可篡改，查询失败仍能结束全部等待', async () => {
  const { state } = await execute(`export default async (_,d) => {
    try { Object.getPrototypeOf(new Map().values()).next = () => ({done:true}); } catch {}
    return Promise.all([d.inspectTask({}),d.taskLogs({})]);
  }`, { respond(request, send, requests) {
    if (requests.length === 2) send({ id: request.id, error: { code: 'fail', message: 'private' } });
  } });
  failed(state, 'execution_failed');
});

test('跨 4096 字节读取的中文响应保持完整', async () => {
  const prefixBytes = Buffer.byteLength('{"id":1,"result":"');
  const result = 'x'.repeat(4095 - prefixBytes) + '中文';
  const { state } = await execute('export default async (_,d) => d.inspectTask({})', {
    respond: (request, send) => send({ id: request.id, result }),
  });
  assert.equal(state.status, 'completed');
  assert.equal(state.result, result);
});

for (const [name, code, options, expected] of [
  ['工具失败', 'export default async (_,d) => d.inspectTask({})', {
    respond: (r, send) => send({ id: r.id, error: { code: 'private', message: 'SECRET_RAW_ERROR' } }),
  }, 'execution_failed'],
  ['调用预算不可 catch 绕过', `export default async (_,d) => {
    try { await d.inspectTask({}); } catch {} return true;
  }`, { config: { maxCalls: 0 } }, 'query_limit'],
  ['累计调用预算', `export default async (_,d) => {
    await d.inspectTask({}); return d.taskLogs({});
  }`, { config: { maxCalls: 1 } }, 'query_limit'],
  ['累计响应预算', `export default async (_,d) => {
    await d.inspectTask({}); return d.taskLogs({});
  }`, { config: { maxOutputBytes: 80 } }, 'output_limit'],
  ['累计参数预算', `export default async (_,d) => {
    await d.inspectTask({a:'1234567890'}); return d.inspectTask({a:'1234567890'});
  }`, { input: {}, config: { maxInputBytes: 25 } }, 'input_limit'],
  ['初始 input 预算', 'export default () => true', { config: { maxInputBytes: 1 } }, 'input_limit'],
  ['响应预算', 'export default async (_,d) => d.inspectTask({})', { config: { maxOutputBytes: 10 } }, 'output_limit'],
  ['最终输出预算', `export default () => '12345'`, { config: { maxOutputBytes: 3 } }, 'output_limit'],
  ['undefined 返回', 'export default () => undefined', {}, 'output_limit'],
  ['BigInt 返回', 'export default () => 1n', {}, 'output_limit'],
  ['循环返回', 'export default () => { const a={};a.a=a;return a }', {}, 'output_limit'],
  ['访问器返回', 'export default () => ({get a(){return 1}})', {}, 'output_limit'],
  ['无 default 函数', 'export const value: number = 1', {}, 'execution_failed'],
  ['语法错误', 'export default async function ( {', {}, 'compile_failed'],
  ['错误原文脱敏', `export default () => { throw new Error('SECRET_RAW_ERROR') }`, {}, 'execution_failed'],
  ['错误 id', 'export default async (_,d) => d.inspectTask({})', {
    respond: (_, send) => send({ id: 999, result: true }),
  }, 'protocol_failed'],
  ['响应缺字段', 'export default async (_,d) => d.inspectTask({})', {
    respond: (r, send) => send({ id: r.id }),
  }, 'protocol_failed'],
  ['响应损坏', 'export default async (_,d) => d.inspectTask({})', {
    respond: (_, send) => send('not-json\n'),
  }, 'protocol_failed'],
  ['启动损坏', '', { raw: '{bad}\n' }, 'protocol_failed'],
]) {
  test(`${name} → ${expected}`, async () => {
    const { state, requests } = await execute(code, options);
    failed(state, expected);
    if (options.config?.maxCalls !== undefined) assert.ok(requests.length <= options.config.maxCalls);
    assert.equal(JSON.stringify({ ...state, compiledCode: undefined }).includes('SECRET_RAW_ERROR'), false);
  });
}
