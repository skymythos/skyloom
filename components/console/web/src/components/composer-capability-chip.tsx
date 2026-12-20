import { useQuery } from "@tanstack/react-query";
import { Plug, Users } from "lucide-react";
import { getMarketplaceAsset } from "../lib/http-api";
import { ComposerReferenceChip } from "./composer-reference-chip";
import { useI18n } from "./use-i18n";

export function ComposerCapabilityChip({ id, kind, onRemove }: { id: string; kind: "agent" | "mcp"; onRemove: () => void }) {
  const { t } = useI18n();
  const asset = useQuery({ queryKey: ["composer-reference", id], queryFn: () => getMarketplaceAsset(id), retry: false, staleTime: 30_000 });
  return <ComposerReferenceChip label={`${kind === "mcp" ? "MCP · " : ""}${asset.data?.displayName || asset.data?.name || t(kind === "agent" ? "chat.composer.agents" : "chat.composer.mcp")}`} icon={kind === "agent" ? Users : Plug}
    removeLabel={t(kind === "agent" ? "chat.composer.removeAgent" : "chat.composer.removeMCP")} onRemove={onRemove} />;
}
