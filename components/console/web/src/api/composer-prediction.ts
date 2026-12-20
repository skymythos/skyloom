import { httpClient } from "./client";
import type { ApiEnvelope } from "./errors";

export interface ComposerPredictionRequest {
  workspaceId: string;
  conversationId: string;
  turnId: string;
  revision: number;
}
export interface ComposerPrediction {
  turnId: string;
  revision: number;
  text: string;
  usage?: unknown;
}

export async function predictComposer(input: ComposerPredictionRequest, signal: AbortSignal): Promise<ComposerPrediction> {
  const result = await httpClient<ApiEnvelope<ComposerPrediction>>("/api/v1/chat/composer-predict", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(input), signal,
  });
  return result.data;
}
