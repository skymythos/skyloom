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

function serializeQuestions(questions: ACPQuestionAnchor[]) {
  return questions.length ? JSON.stringify(questions.map(({ id, turnId, createdAt }) => [id, turnId, createdAt])) : "[]";
}

function projectGroup(group: Group, previous: CachedTurn | undefined, turnId: string, t: Translator): CachedTurn {
  // 按值保存锚点依赖，调用方复用/修改外部锚点数组也不能留下旧位置。
  const questions = serializeQuestions(group.questions);
  const reusable = previous !== undefined && previous.translator === t && previous.questions === questions && isPrefix(previous.events, group.events);
  let state: ACPTurnProjection;
  if (reusable && previous.events.length === group.events.length) state = previous.state;
  else if (reusable && !group.questions.length) state = appendACPTurn(previous.state, group.events, previous.events.length, turnId, t);
  else state = projectACPTurn(group.events, group.questions, turnId, t);
  return { events: group.events, questions, translator: t, state };
}

function canAppendOrderedTail(previous: ChatConversationEvent[], next: ChatConversationEvent[], previousMaxCursor: number): boolean {
  if (next.length < previous.length) return false;
  for (let index = 0; index < previous.length; index++) {
    if (previous[index] !== next[index]) return false;
  }
  let maxCursor = previousMaxCursor;
  for (let index = previous.length; index < next.length; index++) {
    const cursor = next[index]!.cursor;
    if (!Number.isFinite(cursor) || cursor < maxCursor) return false;
    maxCursor = cursor;
  }
  return true;
}

/** 缓存只接受宿主已确认不可变的事件对象/payload；默认与legacy入口一样安全回算。 */
export function createACPTimelineProjector({ immutableEvents = false }: { immutableEvents?: boolean } = {}) {
  let cache = new Map<string, CachedTurn>();
  let previousInput: ChatConversationEvent[] | undefined;
  let previousQuestionsKey = "";
  let previousTranslator: Translator | undefined;
  let previousGroups = new Map<string, Group>();
  let previousOrder: Array<{ turnId: string; position: number; projection: ACPProjection }> = [];
  let previousProjections: ACPProjection[] = [];
  let previousMaxCursor = -Infinity;

  const project = (events: ChatConversationEvent[], questions: ACPQuestionAnchor[] = [], t: Translator = chineseTranslator): ACPProjection[] => {
    const questionsKey = serializeQuestions(questions);
    if (
      immutableEvents
      && previousInput !== undefined
      && previousTranslator === t
      && previousQuestionsKey === questionsKey
      && canAppendOrderedTail(previousInput, events, previousMaxCursor)
    ) {
      if (events.length === previousInput.length) return previousProjections;
      const dirtyTurns = new Set<string>();
      for (let index = previousInput.length; index < events.length; index++) {
        const event = events[index]!;
        const turnId = event.turnId;
        let group = previousGroups.get(turnId);
        if (!group) {
          group = { events: [], positions: [], questions: [] };
          previousGroups.set(turnId, group);
        } else if (!dirtyTurns.has(turnId)) {
          group = { events: group.events.slice(), positions: group.positions.slice(), questions: group.questions };
          previousGroups.set(turnId, group);
        }
        dirtyTurns.add(turnId);
        group.events.push(event);
        group.positions.push(index);
        if (event.cursor > previousMaxCursor) previousMaxCursor = event.cursor;
      }
      for (const turnId of dirtyTurns) {
        const group = previousGroups.get(turnId)!;
        const previousTurn = cache.get(turnId);
        const start = previousTurn ? previousTurn.events.length : 0;
        const state = previousTurn && !group.questions.length
          ? appendACPTurn(previousTurn.state, group.events, start, turnId, t)
          : projectACPTurn(group.events, group.questions, turnId, t);
        cache.set(turnId, { events: group.events, questions: serializeQuestions(group.questions), translator: t, state });
      }
      const result: Array<{ turnId: string; position: number; projection: ACPProjection }> = [];
      let ordinal = 0;
      for (const [turnId, group] of previousGroups) {
        const turn = cache.get(turnId);
        if (turn?.state.projection) {
          result.push({ turnId, position: group.positions[turn.state.firstIndex] ?? events.length + ordinal, projection: turn.state.projection });
        }
        ordinal++;
      }
      result.sort((left, right) => left.position - right.position);
      previousInput = events;
      previousOrder = result;
      previousProjections = result.map(value => value.projection);
      return previousProjections;
    }

    const ordered = orderedEvents(events);
    const groups = groupTurns(ordered, questions);
    const next = new Map<string, CachedTurn>();
    const result: Array<{ turnId: string; position: number; projection: ACPProjection }> = [];
    let ordinal = 0;
    for (const [turnId, group] of groups) {
      const turn = projectGroup(group, immutableEvents ? cache.get(turnId) : undefined, turnId, t);
      if (immutableEvents) next.set(turnId, turn);
      if (turn.state.projection) result.push({ turnId, position: group.positions[turn.state.firstIndex] ?? ordered.length + ordinal, projection: turn.state.projection });
      ordinal++;
    }
    cache = next;
    result.sort((left, right) => left.position - right.position);
    previousProjections = result.map(value => value.projection);
    if (immutableEvents && ordered === events) {
      previousInput = events;
      previousQuestionsKey = questionsKey;
      previousTranslator = t;
      previousGroups = groups;
      previousOrder = result;
      previousMaxCursor = events.length > 0 ? events[events.length - 1]!.cursor : -Infinity;
    } else {
      previousInput = undefined;
      previousGroups = new Map();
      previousOrder = [];
      previousMaxCursor = -Infinity;
    }
    void previousOrder;
    return previousProjections;
  };
  return Object.assign(project, {
    reset: () => {
      cache.clear();
      previousInput = undefined;
      previousQuestionsKey = "";
      previousTranslator = undefined;
      previousGroups.clear();
      previousOrder = [];
      previousProjections = [];
      previousMaxCursor = -Infinity;
    },
  });
}

/** 完整纯投影入口：每次重新读取外部payload，保持旧调用方可变输入的语义。 */
export function projectACPTimeline(events: ChatConversationEvent[], questions: ACPQuestionAnchor[] = [], t: Translator = chineseTranslator): ACPProjection[] {
  return createACPTimelineProjector()(events, questions, t);
}
