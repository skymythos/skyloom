import { createContext, Fragment, useContext, type ReactNode } from "react";
import { createComponentImplementation } from "@a2ui/react";
import { Catalog, ChildListSchema, DynamicBooleanSchema, DynamicStringSchema, DynamicValueSchema } from "@a2ui/web_core/v1_0";
import { z } from "zod";
import { QuestionField } from "../../agent-user-question-field";
import { Button } from "../../ui/button";
import { QUESTION_CATALOG_ID } from "./model";

type ChangeHandler = (name: string, value: unknown, setValue: (value: unknown) => void) => void;
export const FieldChangeContext = createContext<ChangeHandler>(() => {});

const choiceSchema = z.object({ const: z.string().optional(), title: z.string().optional() }).strict();
const fieldSchema = z.object({
  type: z.string().optional(),
  title: z.string().optional(),
  description: z.string().optional(),
  enum: z.array(z.string()).optional(),
  oneOf: z.array(choiceSchema).optional(),
  items: z.object({ type: z.string().optional(), enum: z.array(z.string()).optional(), anyOf: z.array(choiceSchema).optional() }).strict().optional(),
  minimum: z.number().optional(),
  maximum: z.number().optional(),
  minLength: z.number().optional(),
  maxLength: z.number().optional(),
  pattern: z.string().optional(),
  minItems: z.number().optional(),
  maxItems: z.number().optional(),
}).strict();

// 限制为本地构造的事件，不能从组件属性调用函数或远程 RPC。
const eventSchema = z.object({
  event: z.object({
    name: z.enum(["accept", "decline", "cancel"]),
    context: z.object({ answers: z.object({ "@path": z.literal("/answers") }).strict() }).strict(),
  }).strict(),
}).strict().describe("REF:#/$defs/Action");

type ChildRef = string | { id: string; basePath: string };

function renderChildren(children: ChildRef[], buildChild: (id: string, basePath?: string) => ReactNode) {
  return children.map((child) => {
    const id = typeof child === "string" ? child : child.id;
    const basePath = typeof child === "string" ? undefined : child.basePath;
    return <Fragment key={`${id}:${basePath ?? ""}`}>{buildChild(id, basePath)}</Fragment>;
  });
}

const QuestionForm = createComponentImplementation({
  name: "QuestionForm",
  schema: z.object({ questionId: z.string(), fields: ChildListSchema, supplements: ChildListSchema, actions: ChildListSchema, compact: z.boolean(), disabled: DynamicBooleanSchema, submit: eventSchema }).strict(),
}, function QuestionFormView({ props, buildChild }) {
  return <form noValidate aria-labelledby={`question-${props.questionId}`} className="grid min-w-0 gap-2" onSubmit={(event) => {
    event.preventDefault();
    if (!props.disabled) void props.submit();
  }}>
    <div className={props.compact ? "grid min-w-0 gap-2" : "grid min-w-0 gap-4"}>{renderChildren(props.fields, buildChild)}</div>
    <div data-slot="question-actions" className="flex min-w-0 flex-wrap items-start justify-between gap-1">
      {renderChildren(props.supplements, buildChild)}
      <div className="ml-auto flex flex-wrap justify-end gap-1">{renderChildren(props.actions, buildChild)}</div>
    </div>
  </form>;
});

const QuestionFieldComponent = createComponentImplementation({
  name: "QuestionField",
  schema: z.object({
    questionId: z.string(),
    name: z.string(),
    field: fieldSchema,
    compact: z.boolean(),
    supplement: z.boolean(),
    value: DynamicValueSchema,
    error: DynamicStringSchema.optional(),
    disabled: DynamicBooleanSchema,
  }).strict(),
}, function QuestionFieldView({ props }) {
  const change = useContext(FieldChangeContext);
  return <QuestionField
    questionId={props.questionId}
    name={props.name}
    field={props.field}
    value={props.value}
    disabled={props.disabled ?? true}
    error={props.error}
    compact={props.compact}
    supplement={props.supplement}
    onChange={(value) => change(props.name, value, props.setValue as (value: unknown) => void)}
  />;
});

const QuestionAction = createComponentImplementation({
  name: "QuestionAction",
  schema: z.object({
    kind: z.enum(["accept", "decline", "cancel"]),
    label: DynamicStringSchema,
    disabled: DynamicBooleanSchema,
    action: eventSchema.optional(),
  }).strict(),
}, function QuestionActionView({ props }) {
  const submit = props.kind === "accept";
  return <Button
    type={submit ? "submit" : "button"}
    variant={submit ? "default" : "ghost"}
    size="sm"
    disabled={props.disabled ?? true}
    onClick={submit ? undefined : () => { if (!props.disabled) void props.action?.(); }}
  >{props.label}</Button>;
});

export const questionCatalog = new Catalog(QUESTION_CATALOG_ID, "1.0", [
  QuestionForm,
  QuestionFieldComponent,
  QuestionAction,
]);
