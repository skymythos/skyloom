import type { FusionEditionId } from "../edition";

type WorkMode = "all" | "workflow" | "cowork";

declare global {
  interface Window {
    __FUSION_CONFIG__?: { workMode?: WorkMode; edition?: FusionEditionId };
  }
}

function workMode(): WorkMode {
  const mode = typeof window !== "undefined" ? window.__FUSION_CONFIG__?.workMode : undefined;
  return mode === "workflow" || mode === "cowork" ? mode : "all";
}

const COWORK_ONLY_IDS = new Set(["serverless", "managedAgents", "automations", "environments"]);

export function workModeDestinationVisible(id: string): boolean {
  return !(id === "workflow" && workMode() === "cowork") && !(COWORK_ONLY_IDS.has(id) && workMode() === "workflow");
}
