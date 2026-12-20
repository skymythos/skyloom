import type { ActionPayload, AgentToRendererMessage } from "@a2ui/web_core/v1_0";
import type { A2uiQuestionSurfaceProps, QuestionAction, QuestionSurfaceField } from "./types";

export const QUESTION_CATALOG_ID = "https://fusion.local/catalogs/skybot-question/v1";
const ACTION_SOURCE: Record<QuestionAction, string> = {
  accept: "root",
  decline: "action_decline",
  cancel: "action_cancel",
};

const forbiddenFieldNames = new Set(["", "__proto__", "constructor", "prototype"]);

function pointerSegment(value: string): string {
  return value.replace(/~/g, "~0").replace(/\//g, "~1");
}

function validateFields(fields: QuestionSurfaceField[]): void {
  const seen = new Set<string>();
  for (const { name } of fields) {
    if (forbiddenFieldNames.has(name) || seen.has(name)) {
      throw new Error("Question field name cannot be represented by the A2UI data model");
    }
    seen.add(name);
  }
}

export function copyAnswers(answers: Record<string, unknown>): Record<string, unknown> {
  return Object.fromEntries(Object.entries(answers).map(([key, value]) => [
    key,
    Array.isArray(value) ? [...value] : value,
  ]));
}

function questionEvent(name: QuestionAction) {
  return { event: { name, context: { answers: { "@path": "/answers" } } } };
}

function fieldComponent(field: QuestionSurfaceField, questionId: string, index: number) {
  const path = pointerSegment(field.name);
  return {
    id: `field_${index}`,
    component: "QuestionField",
    questionId,
    name: field.name,
    field: field.field,
    compact: field.compact ?? false,
    supplement: field.supplement ?? false,
    value: { "@path": `/answers/${path}` },
    error: { "@path": `/errors/${path}` },
    disabled: { "@path": "/disabled" },
  };
}

function actionComponent(action: QuestionAction) {
  return {
    id: action === "accept" ? "action_accept" : ACTION_SOURCE[action],
    component: "QuestionAction",
    kind: action,
    label: { "@path": `/labels/${action}` },
    disabled: { "@path": "/disabled" },
    ...(action === "accept" ? {} : { action: questionEvent(action) }),
  };
}

export function buildQuestionSurface(
  props: Pick<A2uiQuestionSurfaceProps, "questionId" | "fields" | "answers" | "disabled" | "errors" | "labels">,
  surfaceId: string,
): AgentToRendererMessage {
  validateFields(props.fields);
  const fields = props.fields.map((field, index) => fieldComponent(field, props.questionId, index));
  return {
    version: "1.0",
    createSurface: {
      surfaceId,
      catalogId: QUESTION_CATALOG_ID,
      dataModel: {
        answers: copyAnswers(props.answers),
        errors: { ...props.errors },
        disabled: props.disabled,
        labels: { ...props.labels },
      },
      components: [
        {
          id: "root",
          component: "QuestionForm",
          questionId: props.questionId,
          fields: fields.filter(field => !field.supplement).map(({ id }) => id),
          supplements: fields.filter(field => field.supplement).map(({ id }) => id),
          actions: ["action_cancel", "action_decline", "action_accept"],
          compact: fields.some(field => !field.supplement && field.compact),
          disabled: { "@path": "/disabled" },
          submit: questionEvent("accept"),
        },
        ...fields,
        actionComponent("cancel"),
        actionComponent("decline"),
        actionComponent("accept"),
      ],
    },
  };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function parseQuestionAction(
  action: ActionPayload,
  surfaceId: string,
  disabled: boolean,
): { action: QuestionAction; answers: Record<string, unknown> } | undefined {
  if (disabled || action.surfaceId !== surfaceId) return undefined;
  const name = action.name;
  if (name !== "accept" && name !== "decline" && name !== "cancel") return undefined;
  if (action.sourceComponentId !== ACTION_SOURCE[name]) return undefined;
  if (!isRecord(action.context) || Object.keys(action.context).length !== 1 || !isRecord(action.context.answers)) return undefined;
  return { action: name, answers: copyAnswers(action.context.answers) };
}

function orderedValue(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(orderedValue);
  if (!isRecord(value)) return value;
  return Object.fromEntries(Object.keys(value).sort().map((key) => [key, orderedValue(value[key])]));
}

export function stableKey(value: unknown): string {
  return JSON.stringify(orderedValue(value));
}
