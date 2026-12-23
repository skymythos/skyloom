import { readSync, read, writeSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

// 宿主预载此可信入口，句柄只保存在模块词法作用域。
// stdin 一行启动 → fd3/4 查询 → fd5 一行终态；stdout 仅作日志。
// Node 权限与本层能力裁剪不构成 OS 隔离；超时、取消和内存终止由宿主负责。
const hostProcess = process;
const runtimeVersion = process.version;
const SafeBuffer = Buffer;
const parse = JSON.parse;
const stringify = JSON.stringify;
const byteLength = SafeBuffer.byteLength.bind(SafeBuffer);
const allocate = SafeBuffer.alloc.bind(SafeBuffer);
const ownKeys = Reflect.ownKeys;
const descriptor = Object.getOwnPropertyDescriptor;
const create = Object.create;
const freeze = Object.freeze;
const getPrototype = Object.getPrototypeOf;
const isArray = Array.isArray;
const isInteger = Number.isSafeInteger;
const isFiniteNumber = Number.isFinite;
const SafeError = Error;
const SafeSyntaxError = SyntaxError;
const SafePromise = Promise;
const pending = new Map();
const runtimeURL = import.meta.url;
const startupLimit = 1024 * 1024;
let config;
let compiledCode;
let terminal = false;
let failure;
let calls = 0;
let argumentBytes = 0;
let responseBytes = 0;
let reading = false;
let responseBuffer = allocate(0);

function writeAll(fd, text) {
  const buffer = SafeBuffer.from(text);
  let offset = 0;
  while (offset < buffer.length) {
    const count = writeSync(fd, buffer, offset, buffer.length - offset);
    if (!count) throw new SafeError('protocol_failed');
    offset += count;
  }
}

function record(fields) {
  return Object.assign(create(null), fields);
}

// 固定类别采用黏性失败，用户捕获 SDK 异常后也不能把超预算变成成功。
// 第三次调用且 maxCalls=2 → query_limit；不会写出第三条 RPC。
function fail(code) {
  failure ??= code;
  for (const entry of pending.values()) entry.reject(new SafeError(failure));
  pending.clear();
  return new SafeError(failure);
}

function finish(result) {
  if (terminal) return;
  terminal = true;
  const state = record({ status: failure ? 'failed' : 'completed', runtimeVersion });
  if (compiledCode !== undefined) state.compiledCode = compiledCode;
  if (failure) state.errorCode = failure;
  else state.result = result;
  try {
    writeAll(5, stringify(state) + '\n');
  } finally {
    // 关闭未等待查询、用户微任务和异步句柄；退出不经过用户可篡改入口。
    hostProcess.exit(failure ? 1 : 0);
  }
}

// 仅接受无访问器的 JSON 数据，先复制再序列化，避免 toJSON/getter 改写协议。
// {a:1} → 独立数据；undefined、循环、NaN、稀疏数组 → 指定失败类别。
function copyJSON(value, code, seen = new Set(), depth = 0) {
  if (value === null || typeof value === 'string' || typeof value === 'boolean') return value;
  if (typeof value === 'number' && isFiniteNumber(value)) return value;
  if (typeof value !== 'object' || depth > 100 || seen.has(value)) throw fail(code);
  const array = isArray(value);
  const prototype = getPrototype(value);
  if (!array && prototype !== Object.prototype && prototype !== null) throw fail(code);
  seen.add(value);
  const output = array ? [] : create(null);
  const keys = ownKeys(value);
  for (const key of keys) {
    if (array && key === 'length') continue;
    const property = descriptor(value, key);
    if (!property.enumerable) continue;
    if (typeof key !== 'string' || !('value' in property)) throw fail(code);
    if (array && (!/^(0|[1-9][0-9]*)$/.test(key) || Number(key) >= value.length)) throw fail(code);
    Object.defineProperty(output, key, {
      value: copyJSON(property.value, code, seen, depth + 1), enumerable: true,
    });
  }
  if (array && ownKeys(output).length !== value.length + 1) throw fail(code);
  seen.delete(value);
  return output;
}

function encode(value, code) {
  try {
    return stringify(copyJSON(value, code));
  } catch {
    throw fail(code);
  }
}

function readStartup() {
  const chunks = [];
  const buffer = allocate(4096);
  let size = 0;
  while (size <= startupLimit) {
    const count = readSync(0, buffer, 0, buffer.length, null);
    if (!count) throw fail('protocol_failed');
    const newline = buffer.subarray(0, count).indexOf(10);
    const length = newline < 0 ? count : newline;
    size += length;
    if (size > startupLimit) throw fail('input_limit');
    chunks.push(SafeBuffer.from(buffer.subarray(0, length)));
    if (newline >= 0) return parse(SafeBuffer.concat(chunks).toString('utf8'));
  }
}

function validateStartup(value) {
  if (!value || typeof value !== 'object' || isArray(value) ||
      typeof value.code !== 'string' || !isArray(value.tools)) throw fail('protocol_failed');
  for (const key of ['maxCalls', 'maxInputBytes', 'maxOutputBytes']) {
    if (!isInteger(value[key]) || value[key] < 0) throw fail('protocol_failed');
  }
  const names = new Set();
  for (const name of value.tools) {
    if (typeof name !== 'string' || !/^[A-Za-z][A-Za-z0-9_]*$/.test(name) ||
        ['then', 'constructor', 'prototype', '__proto__'].includes(name) || names.has(name)) {
      throw fail('protocol_failed');
    }
    names.add(name);
  }
  if (byteLength(encode(value.input, 'input_limit')) > value.maxInputBytes) throw fail('input_limit');
  return value;
}

// 响应使用独立 fd 且按 id 关联；乱序 2、1 能正确恢复两个 Promise。
// 未知/重复 id、缺 result/error、损坏 JSON → protocol_failed，错误原文不出终态。
function acceptResponse(line) {
  let message;
  try { message = parse(line); } catch { throw fail('protocol_failed'); }
  if (!message || !isInteger(message.id) || !pending.has(message.id)) throw fail('protocol_failed');
  const hasResult = Object.hasOwn(message, 'result');
  const hasError = Object.hasOwn(message, 'error');
  if (hasResult === hasError) throw fail('protocol_failed');
  const entry = pending.get(message.id);
  if (hasError) {
    if (!message.error || typeof message.error.code !== 'string' ||
        typeof message.error.message !== 'string') throw fail('protocol_failed');
    throw fail('execution_failed');
  }
  pending.delete(message.id);
  entry.resolve(message.result);
}

function readResponses() {
  if (reading || terminal || failure || !pending.size) return;
  reading = true;
  const buffer = allocate(4096);
  read(4, buffer, 0, buffer.length, null, (error, count) => {
    reading = false;
    if (terminal) return;
    try {
      if (error || !count) throw fail('protocol_failed');
      responseBytes += count;
      if (responseBytes > config.maxOutputBytes) throw fail('output_limit');
      // Buffer 拼接保留跨 read 的 UTF-8 字符，不能逐块 toString 截断中文。
      responseBuffer = SafeBuffer.concat([responseBuffer, buffer.subarray(0, count)]);
      let newline;
      while ((newline = responseBuffer.indexOf(10)) >= 0) {
        const line = responseBuffer.subarray(0, newline).toString('utf8');
        responseBuffer = responseBuffer.subarray(newline + 1);
        acceptResponse(line);
      }
      readResponses();
    } catch {
      fail(failure ?? 'protocol_failed');
    }
  });
}

function query(method, args) {
  if (failure || terminal) return SafePromise.reject(new SafeError(failure ?? 'execution_failed'));
  try {
    if (calls >= config.maxCalls) throw fail('query_limit');
    if (!args || typeof args !== 'object' || isArray(args)) throw fail('input_limit');
    const encoded = encode(args, 'input_limit');
    argumentBytes += byteLength(encoded);
    if (argumentBytes > config.maxInputBytes) throw fail('input_limit');
    const id = ++calls;
    const request = stringify(record({ id, method, arguments: parse(encoded) })) + '\n';
    return new SafePromise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      try { writeAll(3, request); } catch { fail('protocol_failed'); }
      readResponses();
    });
  } catch {
    return SafePromise.reject(new SafeError(failure ?? 'execution_failed'));
  }
}

function makeSDK() {
  const sdk = create(null);
  for (const method of config.tools) sdk[method] = freeze(async (args) => query(method, args));
  return freeze(sdk);
}

// 深冻结标准内建及其方法，保护 Promise、JSON、容器等可信桥依赖。
// 同一 realm 保留普通 JS 数据处理；任何篡改均抛错，不能替换终态序列化。
function freezeGraph(root, seen = new Set()) {
  if (root === null || !['object', 'function'].includes(typeof root) || seen.has(root)) return;
  seen.add(root);
  for (const key of ownKeys(root)) {
    const property = descriptor(root, key);
    if ('value' in property) freezeGraph(property.value, seen);
    if (property.get) freezeGraph(property.get, seen);
    if (property.set) freezeGraph(property.set, seen);
  }
  freezeGraph(getPrototype(root), seen);
  freeze(root);
}

function restrictGlobals() {
  const standard = new Set((
    'globalThis Infinity NaN undefined Object Function Boolean Symbol Error AggregateError ' +
    'EvalError RangeError ReferenceError SyntaxError TypeError URIError Number BigInt Math Date ' +
    'String RegExp Array Int8Array Uint8Array Uint8ClampedArray Int16Array Uint16Array Int32Array ' +
    'Uint32Array Float16Array Float32Array Float64Array BigInt64Array BigUint64Array Map Set ' +
    'WeakMap WeakSet ArrayBuffer SharedArrayBuffer DataView Atomics JSON Promise Reflect Proxy ' +
    'Intl WeakRef FinalizationRegistry Iterator parseFloat parseInt isFinite isNaN ' +
    'decodeURI decodeURIComponent encodeURI encodeURIComponent escape unescape'
  ).split(' '));
  // 不暴露 Node console 的 _stdout 等句柄，只给出字符串/JSON 日志函数。
  const log = freeze((...args) => {
    try {
      const text = args.map((value) => typeof value === 'string' ? value : encode(value, 'execution_failed')).join(' ');
      writeSync(1, text + '\n');
    } catch { throw fail(failure ?? 'execution_failed'); }
  });
  const consoleObject = create(null);
  for (const name of ['log', 'info', 'warn', 'error', 'debug']) consoleObject[name] = log;
  globalThis.console = freeze(consoleObject);
  for (const name of ownKeys(globalThis)) {
    if (standard.has(name) || name === 'console') continue;
    if (!Reflect.deleteProperty(globalThis, name)) throw fail('execution_failed');
  }
  const seen = new Set();
  for (const name of standard) {
    if (name !== 'globalThis') freezeGraph(globalThis[name], seen);
  }
  // 迭代器的专有原型不从构造器可达；冻结它们，防止清理 pending 时 next 被替换。
  for (const iterator of [[][Symbol.iterator](), new Map().values(), new Set().values(),
    ''[Symbol.iterator](), ''.matchAll(/x/g)]) freezeGraph(getPrototype(iterator), seen);
  freeze(globalThis);
}

function installImportBarrier(userURL) {
  let resolved = false;
  let loaded = false;
  registerHooks({
    resolve(specifier, context) {
      if (resolved || specifier !== userURL || context.parentURL !== runtimeURL) {
        throw new SafeError('execution_failed');
      }
      resolved = true;
      return { url: userURL, shortCircuit: true };
    },
    load(url) {
      if (loaded || url !== userURL) throw new SafeError('execution_failed');
      loaded = true;
      return { format: 'module', source: compiledCode, shortCircuit: true };
    },
  });
}

async function run() {
  try { config = validateStartup(readStartup()); }
  catch { fail(failure ?? 'protocol_failed'); return finish(); }
  try { compiledCode = stripTypeScriptTypes(config.code, { mode: 'strip' }); }
  catch { fail('compile_failed'); return finish(); }
  const userURL = 'data:text/javascript;base64,' + SafeBuffer.from(compiledCode).toString('base64');
  const sdk = makeSDK();
  try {
    installImportBarrier(userURL);
    restrictGlobals();
    const module = await import(userURL);
    if (typeof module.default !== 'function') throw fail('execution_failed');
    const result = await module.default(config.input, sdk);
    if (pending.size) throw fail('protocol_failed');
    const encoded = encode(result, 'output_limit');
    if (byteLength(encoded) > config.maxOutputBytes) throw fail('output_limit');
    finish(parse(encoded));
  } catch (error) {
    fail(failure ?? (error instanceof SafeSyntaxError ? 'compile_failed' : 'execution_failed'));
    finish();
  }
}

// 未等待的 rejection/顶层异常也只能生成固定类别，不泄漏错误文本。
hostProcess.on('uncaughtException', () => { fail('execution_failed'); finish(); });
hostProcess.on('unhandledRejection', () => { fail('execution_failed'); finish(); });
await run();
