import type { QuestionFieldDefinition } from "../../agent-user-question-field";

export type QuestionAction = "accept" | "decline" | "cancel";

export type QuestionSurfaceField = {
  name: string;
  field: QuestionFieldDefinition;
  compact?: boolean;
  supplement?: boolean;
};

export type A2uiQuestionSurfaceProps = {
  scopeKey: string;
  questionId: string;
  fields: QuestionSurfaceField[];
  answers: Record<string, unknown>;
  disabled: boolean;
  errors: Record<string, string | undefined>;
  labels: Record<QuestionAction, string>;
  onChange: (name: string, value: unknown) => void;
  onAction: (action: QuestionAction, answers: Record<string, unknown>) => void;
};
