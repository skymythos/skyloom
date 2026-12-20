import type { Translator } from "../lib/i18n";
import type { ChatConversationEvent } from "../lib/types";
import { chineseTranslator, type ACPProjection, type ACPQuestionAnchor } from "./agent-acp-frames";
import { appendACPTurn, projectACPTurn, type ACPTurnProjection } from "./agent-acp-projection";

type Group = { events: ChatConversationEvent[]; positions: number[]; questions: ACPQuestionAnchor[] };
type CachedTurn = { events: ChatConversationEvent[]; questions: string; translator: Translator; state: ACPTurnProjection };

function orderedEvents(events: ChatConversationEvent[]) {
  for (let index = 0; index < events.length; index++) {
    if (!Number.isFinite(events[index].cursor) || index > 0 && events[index - 1].cursor > events[index].cursor) {
      // 保留原sort的稳定重复cursor语义，不使用会去重的历史merge helper。
      return [...events].sort((left, right) => left.cursor - right.cursor);
    }
  }
  return events;
}

function groupTurns(events: ChatConversationEvent[], questions: ACPQuestionAnchor[]) {
  const groups = new Map<string, Group>();
  const groupFor = (id: string) => {
    let group = groups.get(id);
    if (!group) { group = { events: [], positions: [], questions: [] }; groups.set(id, group); }
    return group;
  };
  events.forEach((event, position) => { const group = groupFor(event.turnId); group.events.push(event); group.positions.push(position); });
  for (const question of questions) groupFor(question.turnId).questions.push(question);
  return groups;
}

function isPrefix(previous: ChatConversationEvent[], next: ChatConversationEvent[]) {
  return previous.length <= next.length && previous.every((event, index) => event === next[index]);
}

function projectGroup(group: Group, previous: CachedTurn | undefined, turnId: string, t: Translator): CachedTurn {
  // 按值保存锚点依赖，调用方复用/修改外部锚点数组也不能留下旧位置。
  const questions = JSON.stringify(group.questions.map(({ id, turnId, createdAt }) => [id, turnId, createdAt]));
  const reusable = previous !== undefined && previous.translator === t && previous.questions === questions && isPrefix(previous.events, group.events);
  let state: ACPTurnProjection;
  if (reusable && previous.events.length === group.events.length) state = previous.state;
  else if (reusable && !group.questions.length) state = appendACPTurn(previous.state, group.events, previous.events.length, turnId, t);
  else state = projectACPTurn(group.events, group.questions, turnId, t);
  return { events: group.events, questions, translator: t, state };
}

/** 缓存只接受宿主已确认不可变的事件对象/payload；默认与legacy入口一样安全回算。 */
export function createACPTimelineProjector({ immutableEvents = false }: { immutableEvents?: boolean } = {}) {
  let cache = new Map<string, CachedTurn>();
  const project = (events: ChatConversationEvent[], questions: ACPQuestionAnchor[] = [], t: Translator = chineseTranslator): ACPProjection[] => {
    const ordered = orderedEvents(events);
    const next = new Map<string, CachedTurn>();
    const result: Array<{ position: number; projection: ACPProjection }> = [];
    let ordinal = 0;
    for (const [turnId, group] of groupTurns(ordered, questions)) {
      const turn = projectGroup(group, immutableEvents ? cache.get(turnId) : undefined, turnId, t);
      if (immutableEvents) next.set(turnId, turn);
      if (turn.state.projection) result.push({ position: group.positions[turn.state.firstIndex] ?? ordered.length + ordinal, projection: turn.state.projection });
      ordinal++;
    }
    // 不保留已移出当前历史窗口的Turn；scope变更由宿主创建新factory或显式reset。
    cache = next;
    return result.sort((left, right) => left.position - right.position).map(value => value.projection);
  };
  return Object.assign(project, { reset: () => { cache.clear(); } });
}

/** 完整纯投影入口：每次重新读取外部payload，保持旧调用方可变输入的语义。 */
export function projectACPTimeline(events: ChatConversationEvent[], questions: ACPQuestionAnchor[] = [], t: Translator = chineseTranslator): ACPProjection[] {
  return createACPTimelineProjector()(events, questions, t);
}
