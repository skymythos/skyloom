import { expect, it } from "vitest";
import { mergeChatEvents } from "./chat-event-projection";
import type { ChatConversationEvent } from "./types";
const event = (cursor: number, data: unknown = {}): ChatConversationEvent => ({ cursor, sequence: cursor, turnId: "turn", type: "agent.acp", data, occurredAt: "" });

it("历史批次与领先SSE有序去重，同cursor接受新载荷，不修改旧数组", () => {
  const old = [event(1), event(5), event(9)];
  const replacement = event(5, { updated: true });
  const result = mergeChatEvents(old, [event(2), replacement, event(7)]);
  expect(result.map(value => value.cursor)).toEqual([1, 2, 5, 7, 9]);
  expect(result[2]).toBe(replacement);
  expect(result[0]).toBe(old[0]);
  expect(old.map(value => value.cursor)).toEqual([1, 5, 9]);
  expect(mergeChatEvents(result, [replacement])).toBe(result);
});

it("旧未排序及重复cursor接受末次载荷，外部数组原地变化不污染缓存", () => {
  const replacement = event(3, { final: true });
  const source = [event(3), event(1), replacement, event(2)];
  const result = mergeChatEvents(source, []);
  expect(result.map(value => value.cursor)).toEqual([1, 2, 3]);
  expect(result[2]).toBe(replacement);
  source.splice(1, 1, event(4));
  expect(mergeChatEvents(source, []).map(value => value.cursor)).toEqual([2, 3, 4]);
  expect(result.map(value => value.cursor)).toEqual([1, 2, 3]);
});

it.each([10_000, 20_000, 40_000])("%i条历史按200批追加不重读全部前缀cursor", count => {
  let reads = 0;
  const source = Array.from({ length: count }, (_, index) => ({ ...event(index + 1), get cursor() { reads++; return index + 1; } }));
  let result: ChatConversationEvent[] = [];
  for (let start = 0; start < source.length; start += 200) result = mergeChatEvents(result, source.slice(start, start + 200));
  expect(result).toHaveLength(count);
  // 原全量Map/sort会随页数平方增长；预算仅约束业务cursor访问，不隐瞒扁平数组的引用复制。
  expect(reads).toBeLessThan(count * 3);
});

it("高位SSE已存在时，仅比较历史批次覆盖区间和对数边界", () => {
  let reads = 0;
  const make = (cursor: number) => ({ ...event(cursor), get cursor() { reads++; return cursor; } });
  const before = mergeChatEvents(Array.from({ length: 20_000 }, (_, i) => make(i + 1)).concat(make(40_001)), []);
  reads = 0;
  const result = mergeChatEvents(before, Array.from({ length: 200 }, (_, i) => make(20_001 + i)));
  expect(reads).toBeLessThan(1000);
  expect(result).toHaveLength(20_201);
  expect(result.at(-1)).toBe(before.at(-1));
});
