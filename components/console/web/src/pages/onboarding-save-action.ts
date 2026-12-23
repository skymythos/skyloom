export type OnboardingSaveAction = {
  section: "gateway" | "chat-agent" | "embedding" | "connectors" | "webhook";
  disabled: boolean;
  submit: () => Promise<void>;
};
