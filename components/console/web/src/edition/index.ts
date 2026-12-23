import { ceEdition } from "./ce";
import type { ConsoleEditionPlugin, FusionEditionId } from "./types";

export type { ConsoleEditionPlugin, EditionCapabilities, EditionPreloadEntry, FusionEditionId } from "./types";

export function resolveRuntimeEdition(): FusionEditionId {
  return "ce";
}

export function activeEdition(): ConsoleEditionPlugin {
  return ceEdition;
}
