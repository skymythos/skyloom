import { FUSION_UI_SCHEMA_VERSION, UI_ARTIFACT_LIMITS, type UiArtifactBinding } from "./contract";
import { GenerativeUiArtifact } from "./message-part";
import { utf8ByteLength } from "./validate";

/** 只识别持久正文显式声明的协议，不从自然语言或 Markdown 猜测 UI。 */
export function persistedToolArtifact(text: string, truncated: boolean): unknown | undefined {
  if (truncated || utf8ByteLength(text) > UI_ARTIFACT_LIMITS.maxPayloadBytes) return undefined;
  try {
    const decoded: unknown = JSON.parse(text);
    if (!decoded || typeof decoded !== "object" || Array.isArray(decoded)) return undefined;
    const record = decoded as Record<string, unknown>;
    const candidate = "output" in record ? record.output : record;
    if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) return undefined;
    const envelope = candidate as Record<string, unknown>;
    return envelope.schemaVersion === FUSION_UI_SCHEMA_VERSION ? envelope : undefined;
  } catch { return undefined; }
}

export function PersistedToolArtifact({ text, truncated, binding }: { text: string; truncated: boolean; binding: UiArtifactBinding }) {
  const candidate = persistedToolArtifact(text, truncated);
  return candidate ? <GenerativeUiArtifact candidate={candidate} binding={binding} mode="persisted" /> : null;
}
