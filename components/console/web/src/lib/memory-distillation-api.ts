import { createRequestId } from "./request-id";
import { memoryDistillationGet, memoryDistillationSave } from "../api/generated/platform-config/platform-config";
import type { MemoryDistillationOverview, MemoryDistillationSaveRequest } from "../api/generated/models";

export type { MemoryDistillationOverview, MemoryDistillationSaveRequest };

export async function getMemoryDistillation(): Promise<MemoryDistillationOverview> {
  return (await memoryDistillationGet()).data;
}

export async function saveMemoryDistillation(input: MemoryDistillationSaveRequest): Promise<MemoryDistillationOverview> {
  return (await memoryDistillationSave(input, {
    headers: { "Idempotency-Key": createRequestId() },
  })).data;
}
