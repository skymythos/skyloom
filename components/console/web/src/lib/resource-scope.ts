export type ResourceScope = "workspace" | "public";
export type MarketplaceCatalogScope = "all" | ResourceScope;

export function readResourceScope(params: URLSearchParams): ResourceScope | null {
  const scopes = params.getAll("scope");
  if (scopes.length === 0) return "workspace";
  const [scope] = scopes;
  if (scopes.length === 1 && (scope === "workspace" || scope === "public")) return scope;
  return null;
}

export function readMarketplaceCatalogScope(params: URLSearchParams): MarketplaceCatalogScope | null {
  const scopes = params.getAll("scope");
  if (scopes.length === 0) return "all";
  const [scope] = scopes;
  if (scopes.length === 1 && (scope === "all" || scope === "workspace" || scope === "public")) return scope;
  return null;
}
