import { useQuery } from "@tanstack/react-query";
import {
  skybotPersonalModelKeyDelete, skybotPersonalModelKeySet, skybotPersonalModelKeyStatus,
} from "../api/generated/skybot-personal-model-keys/skybot-personal-model-keys";
import { createRequestId } from "./request-id";

export const personalModelConnectorId = "model:chatgpt-subscription";

export const deepSeekPersonalModel = { name: "DeepSeek", provider: "deepseek", keys: ["personal-deepseek"], keySite: "https://platform.deepseek.com/api_keys" } as const;

export const skybotModelProviders = [
  { name: "OpenAI", provider: "chatgpt", keys: ["personal-openai"], keySite: "https://platform.openai.com/api-keys" },
  { name: "Claude", provider: "claude", keys: ["personal-claude"], keySite: "https://platform.claude.com/settings/keys" },
  { name: "Qwen", provider: "qwen", keys: ["personal-qwen", "personal-qwen-beijing"], keySite: "https://www.alibabacloud.com/help/en/model-studio/get-api-key" },
  deepSeekPersonalModel,
] as const;

type SkybotModelProvider = (typeof skybotModelProviders)[number];
export type PersonalModelKey = Awaited<ReturnType<typeof skybotPersonalModelKeyStatus>>["data"][number];
type PersonalModelGateway = SkybotModelProvider["keys"][number];

export const personalModelKeyQuery = (userId: string) => ["skybot-personal-model-keys", userId] as const;
export const personalModelWriteKey = (userId: string) => ["skybot-personal-model-key-write", userId] as const;

export function useSkybotPersonalModelKeys(userId: string) {
  return useQuery({
    queryKey: personalModelKeyQuery(userId),
    queryFn: async ({ signal }) => {
      const { data } = await skybotPersonalModelKeyStatus({ signal });
      if (!Array.isArray(data)) throw new Error("Personal model key status is invalid");
      return data;
    },
    enabled: Boolean(userId),
    retry: false,
  });
}

export async function writePersonalModelKey(gatewayId: PersonalModelGateway, expectedRevision: number, apiKey?: string) {
  const options = { headers: { "Idempotency-Key": createRequestId() } };
  if (apiKey === undefined) return (await skybotPersonalModelKeyDelete({ gatewayId, expectedRevision }, options)).data;
  return (await skybotPersonalModelKeySet({ gatewayId, expectedRevision, apiKey }, options)).data;
}
