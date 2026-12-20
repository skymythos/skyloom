import { AssistantRuntimeProvider, ComposerPrimitive, useExternalStoreRuntime, type ExternalStoreAdapter, type ThreadMessageLike } from "@assistant-ui/react";
import { forwardRef, useLayoutEffect, useRef, type ComponentPropsWithoutRef, type ReactNode, type Ref } from "react";

export type AssistantComposerProps = Omit<ComponentPropsWithoutRef<"form">, "children"> & {
  scope: string;
  value: string;
  onSend: (text: string) => void | Promise<void>;
  disabled?: boolean;
  isSendDisabled?: boolean;
  children: ReactNode;
};

export const AssistantComposer = forwardRef<HTMLFormElement, AssistantComposerProps>(function AssistantComposer(props, ref) {
  return <ScopedComposer key={props.scope} {...props} formRef={ref} />;
});

function ScopedComposer({ scope: _scope, value, onSend, disabled, isSendDisabled, children, onSubmit, formRef, ...formProps }: AssistantComposerProps & { formRef: Ref<HTMLFormElement> }) {
  const inFlight = useRef(false);
  const currentValue = useRef(value);
  currentValue.current = value;
  // 输入、队列和持久发送由宿主管理；此最小 runtime 只让 ComposerPrimitive.Root 执行 send。
  const adapter: ExternalStoreAdapter<ThreadMessageLike> = {
    messages: [],
    convertMessage: (message) => message,
    isDisabled: disabled,
    isSendDisabled: isSendDisabled || !value.trim(),
    onNew: async (message) => {
      if (message.role !== "user") return;
      const text = message.content.filter((part) => part.type === "text").map((part) => part.text).join("");
      if (inFlight.current) return;
      inFlight.current = true;
      try { await onSend(text); }
      finally { inFlight.current = false; }
    },
  };
  const runtime = useExternalStoreRuntime<ThreadMessageLike>(adapter);
  useLayoutEffect(() => {
    runtime.thread.composer.setText(value);
  }, [runtime, value]);
  return <AssistantRuntimeProvider runtime={runtime}>
    <ComposerPrimitive.Root {...formProps} ref={formRef} onSubmit={(event) => {
      // 外部受控草稿是权威。提交前同步到库；库清理自己的 composer 不得覆盖晚到的用户草稿。
      runtime.thread.composer.setText(value);
      onSubmit?.(event);
      // 库发送后会清空内部 composer；恢复当前外部草稿，失败时重试入口仍可用。
      queueMicrotask(() => runtime.thread.composer.setText(currentValue.current));
    }}>{children}</ComposerPrimitive.Root>
  </AssistantRuntimeProvider>;
}
