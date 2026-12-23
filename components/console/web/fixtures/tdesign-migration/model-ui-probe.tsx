import { createRoot } from "react-dom/client";
import { GenerativeUiArtifact } from "../../src/components/assistant-ui/generative-ui/message-part";

declare const __MODEL_UI__: unknown;
createRoot(document.getElementById("root")!).render(
  <main className="min-w-0 p-6">
    <GenerativeUiArtifact mode="persisted" candidate={__MODEL_UI__} binding={{ artifactId: "real-provider-ui", source: { workspaceId: "verification", scopeKey: "real-provider-model-tool", messageId: "real-provider-ui" } }} />
  </main>,
);
