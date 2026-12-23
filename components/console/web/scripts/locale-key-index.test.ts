import { runInNewContext } from "node:vm";
import { expect, it } from "vitest";
import { keyIndexSource } from "./locale-catalog";
import { messages } from "../src/lib/i18n/catalog-source";

it("键数组生成与原数字映射和枚举顺序相同，保留特殊自有键", () => {
  const keys = ["chat.history.loadFailed", "__proto__", "constructor", "prototype", "toString", "hasOwnProperty", "2", "1", "中文\n键"];
  const expected = Object.fromEntries(keys.map((key, index) => [key, index]));
  const actual = runInNewContext(keyIndexSource(keys)) as Record<string, number>;
  expect(Object.getPrototypeOf(actual)).toBeNull();
  expect(Object.keys(actual)).toEqual(Object.keys(expected));
  for (const key of keys) {
    expect(Object.hasOwn(actual, key)).toBe(true);
    expect(actual[key]).toBe(expected[key]);
  }
});

it("临时键数组只存在于初始化调用，空目录仍返回安全record", () => {
  const context: Record<string, unknown> = {};
  const actual = runInNewContext(keyIndexSource([]), context);
  expect(Object.keys(actual)).toEqual([]);
  expect(Object.getPrototypeOf(actual)).toBeNull();
  expect(Object.hasOwn(context, "keys")).toBe(false);
});

it("真实全量目录前缀差分编码无损还原全部键与顺序，且显著缩小模块体积", () => {
  const keys = Object.keys(messages);
  const generated = keyIndexSource(keys);
  expect(generated.length).toBeLessThan(JSON.stringify(keys).length * 0.5);
  const actual = runInNewContext(generated) as Record<string, number>;
  expect(Object.getPrototypeOf(actual)).toBeNull();
  expect(Object.keys(actual)).toEqual(keys);
  for (let i = 0; i < keys.length; i++) {
    expect(actual[keys[i]!]).toBe(i);
  }
});

it("包含分隔符或空字符串键时仍无损回退并正确还原", () => {
  const special = ["", "a|b", "a~c", "__proto__"];
  const actual = runInNewContext(keyIndexSource(special)) as Record<string, number>;
  expect(Object.keys(actual)).toEqual(special);
  for (let i = 0; i < special.length; i++) expect(actual[special[i]!]).toBe(i);

  const singleEmpty = runInNewContext(keyIndexSource([""])) as Record<string, number>;
  expect(Object.keys(singleEmpty)).toEqual([""]);
  expect(singleEmpty[""]).toBe(0);
});
