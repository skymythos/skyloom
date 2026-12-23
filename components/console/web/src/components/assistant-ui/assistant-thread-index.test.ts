import { expect, it, vi } from "vitest";
import { indexAssistantThreadItems } from "./assistant-thread-index";

it("有ID selector时索引不读取消息正文，不执行完整投影", () => {
  const items = Array.from({ length: 100 }, (_, index) => ({ id: `message:${index}` }));
  const convert = vi.fn(() => { throw new Error("index must not convert content"); });
  const identify = vi.fn((item: { id: string }) => item.id);
  const indexed = indexAssistantThreadItems(items, convert, identify);
  expect(indexed.size).toBe(items.length);
  expect(indexed.get(items[0].id)).toBe(items[0]);
  expect(convert).not.toHaveBeenCalled();
  expect(identify).toHaveBeenCalledTimes(items.length);
});

it("未传selector的旧消费者仍从完整投影读取ID", () => {
  const items = [{ id: "one" }, { id: "two" }];
  const convert = vi.fn((item: { id: string }) => ({ id: `projected:${item.id}` }));
  const indexed = indexAssistantThreadItems(items, convert);
  expect([...indexed.keys()]).toEqual(["projected:one", "projected:two"]);
  expect(convert).toHaveBeenCalledTimes(items.length);
});

it.each([false, true])("空ID和重复ID保持拒绝（selector=%s）", selector => {
  const index = (items: Array<{ id: string }>) => indexAssistantThreadItems(items, item => item, selector ? item => item.id : undefined);
  expect(() => index([{ id: "" }])).toThrow("Assistant thread message needs a stable id");
  expect(() => index([{ id: "same" }, { id: "same" }])).toThrow("Duplicate assistant thread message id: same");
});
