import { personalInstructionsGet, personalInstructionsSave } from "../api/generated/identity/identity";
import type { PersonalInstructions, SavePersonalInstructionsInput } from "../api/generated/models";
import { ApiClientError } from "../api/errors";

function validate(ownerId: string, value: unknown): PersonalInstructions {
  const item = value as Partial<PersonalInstructions> | null | undefined;
  if (!item || typeof item !== "object" || Array.isArray(item) || typeof item.userId !== "string" || !item.userId
    || typeof item.text !== "string" || typeof item.enabled !== "boolean" || !Number.isSafeInteger(item.revision)
    || item.revision! < 0 || typeof item.updatedAt !== "string") {
    throw new ApiClientError(502, "personal_instructions.invalid_response", "Invalid personal instructions response", value);
  }
  if (item.userId !== ownerId) {
    throw new ApiClientError(403, "personal_instructions.identity_mismatch", "Personal instructions identity mismatch", value);
  }
  return item as PersonalInstructions;
}

export async function getPersonalInstructions(ownerId: string, signal?: AbortSignal) {
  return validate(ownerId, (await personalInstructionsGet({ signal })).data);
}

export async function savePersonalInstructions(ownerId: string, input: SavePersonalInstructionsInput, signal?: AbortSignal) {
  const { text, enabled, expectedRevision } = input;
  return validate(ownerId, (await personalInstructionsSave({ text, enabled, expectedRevision }, { signal })).data);
}
