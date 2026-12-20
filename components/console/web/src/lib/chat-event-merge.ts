import type { ChatConversationEvent } from "./types";

// 数组只由不可变更新产生；记住已验证的顺序，补下一页时不重新扫描整个历史前缀。
const ordered = new WeakSet<ChatConversationEvent[]>();
export function orderedChatEvents(events: ChatConversationEvent[]) {
  if (ordered.has(events)) return events;
  let previous = -Infinity;
  for (const event of events) {
    if (event.cursor <= previous) {
      const byCursor = new Map(events.map(value => [value.cursor, value]));
      return markChatEventsOrdered([...byCursor.values()].sort((a, b) => a.cursor - b.cursor));
    }
    previous = event.cursor;
  }
  // 不缓存外部数组：它之后即使被原调用方修改，也不能污染已合并结果。
  return markChatEventsOrdered(events.slice());
}

export function markChatEventsOrdered(events: ChatConversationEvent[]) {
  // 只有本模块和SSE插入产生的新数组可登记；开发态显式拒绝原地修改。
  if (import.meta.env?.DEV) Object.freeze(events);
  ordered.add(events);
  return events;
}

function boundary(events: ChatConversationEvent[], cursor: number, inclusive: boolean) {
  let low = 0, high = events.length;
  while (low < high) {
    const middle = (low + high) >>> 1;
    if (events[middle].cursor < cursor || inclusive && events[middle].cursor === cursor) low = middle + 1;
    else high = middle;
  }
  return low;
}

/** 唯一cursor按序合并；同cursor仍由incoming覆盖，未改变的事件保留对象身份。 */
export function mergeOrderedChatEvents(current: ChatConversationEvent[], incoming: ChatConversationEvent[]) {
  const before = orderedChatEvents(current), batch = orderedChatEvents(incoming);
  if (!batch.length) return before;
  if (!before.length) return batch;
  if (before.at(-1)!.cursor < batch[0].cursor) return markChatEventsOrdered(before.concat(batch));
  if (batch.at(-1)!.cursor < before[0].cursor) return markChatEventsOrdered(batch.concat(before));
  const start = boundary(before, batch[0].cursor, false);
  const end = boundary(before, batch.at(-1)!.cursor, true);
  const middle: ChatConversationEvent[] = [];
  let left = start, right = 0, changed = false;
  while (left < end || right < batch.length) {
    const old = before[left], next = batch[right];
    if (left < end && (!next || old.cursor < next.cursor)) { middle.push(old); left++; }
    else if (left < end && next && old.cursor === next.cursor) {
      middle.push(next); changed ||= old !== next; left++; right++;
    } else { middle.push(next); changed = true; right++; }
  }
  if (!changed) return before;
  // 只比较重叠范围的cursor；不可变扁平数组仍需复制引用，不声称这部分成本为常数。
  return markChatEventsOrdered(before.slice(0, start).concat(middle, before.slice(end)));
}
