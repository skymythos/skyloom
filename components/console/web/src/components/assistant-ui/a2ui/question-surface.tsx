import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { A2uiSurface, type ReactCatalogComponent } from "@a2ui/react";
import { MessageProcessor, STRICT_VALIDATION, type SurfaceModel } from "@a2ui/web_core/v1_0";
import { FieldChangeContext, questionCatalog } from "./catalog";
import { buildQuestionSurface, copyAnswers, parseQuestionAction, stableKey } from "./model";
import type { A2uiQuestionSurfaceProps } from "./types";

type LatestProps = { current: A2uiQuestionSurfaceProps };
type QuestionSession = {
  processor: MessageProcessor<ReactCatalogComponent>;
  surface: SurfaceModel<ReactCatalogComponent>;
  active: boolean;
  last: { answers: string; errors: string; disabled: boolean; labels: string };
};
type SessionState = { session: QuestionSession } | { error: unknown } | undefined;

let nextSurfaceId = 0;

function createSession(latest: LatestProps): QuestionSession {
  const surfaceId = `skybot_question_${++nextSurfaceId}`;
  let session: QuestionSession | undefined;
  const processor = new MessageProcessor<ReactCatalogComponent>([questionCatalog], (payload) => {
    if (!session?.active) return;
    const result = parseQuestionAction(payload, surfaceId, latest.current.disabled);
    if (result) latest.current.onAction(result.action, result.answers);
  }, {
    version: "1.0",
    validationConfig: {
      ...STRICT_VALIDATION,
      targetVersion: "1.0",
      allowedMessages: ["createSurface", "updateComponents", "updateDataModel", "deleteSurface"],
    },
  });
  try {
    const props = latest.current;
    processor.processMessages(buildQuestionSurface(props, surfaceId));
    const surface = processor.getSurface(surfaceId);
    if (!surface) throw new Error("Question surface was not created");
    session = {
      processor,
      surface,
      active: true,
      last: { answers: stableKey(props.answers), errors: stableKey(props.errors), disabled: props.disabled, labels: stableKey(props.labels) },
    };
    return session;
  } catch (error) {
    processor.dispose();
    throw error;
  }
}

function updateData(session: QuestionSession, path: string, value: unknown): void {
  session.processor.processMessages({ version: "1.0", updateDataModel: { surfaceId: session.surface.id, path, value } });
}

function syncData(session: QuestionSession, props: A2uiQuestionSurfaceProps): void {
  const answersKey = stableKey(props.answers);
  if (answersKey !== session.last.answers) {
    session.last.answers = answersKey;
    if (answersKey !== stableKey(session.surface.dataModel.get("/answers"))) {
      updateData(session, "/answers", copyAnswers(props.answers));
    }
  }
  const errorsKey = stableKey(props.errors);
  if (errorsKey !== session.last.errors) {
    session.last.errors = errorsKey;
    updateData(session, "/errors", { ...props.errors });
  }
  if (props.disabled !== session.last.disabled) {
    session.last.disabled = props.disabled;
    updateData(session, "/disabled", props.disabled);
  }
  const labelsKey = stableKey(props.labels);
  if (labelsKey !== session.last.labels) {
    session.last.labels = labelsKey;
    updateData(session, "/labels", { ...props.labels });
  }
}

function SessionSurface(props: A2uiQuestionSurfaceProps) {
  const latest = useRef(props);
  latest.current = props;
  const [state, setState] = useState<SessionState>();

  useEffect(() => {
    let session: QuestionSession | undefined;
    try {
      session = createSession(latest);
      setState({ session });
    } catch (error) {
      setState({ error });
    }
    return () => {
      if (session) {
        session.active = false;
        session.processor.dispose();
      }
    };
  }, []);

  useLayoutEffect(() => {
    if (!state || !("session" in state) || !state.session.active) return;
    try {
      syncData(state.session, props);
    } catch (error) {
      setState({ error });
    }
  }, [state, props]);

  if (!state) return null;
  if ("error" in state) throw state.error;
  const session = state.session;
  return <div data-slot="a2ui-question-surface">
    <FieldChangeContext.Provider value={(name, value, setValue) => {
      if (!session.active || latest.current.disabled) return;
      setValue(value);
      latest.current.onChange(name, value);
    }}>
      <A2uiSurface surface={session.surface} />
    </FieldChangeContext.Provider>
  </div>;
}

export function A2uiQuestionSurface(props: A2uiQuestionSurfaceProps) {
  const identity = stableKey([props.scopeKey, props.questionId, props.fields]);
  return <SessionSurface key={identity} {...props} />;
}
