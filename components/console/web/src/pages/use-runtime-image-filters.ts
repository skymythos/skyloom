import { useEffect, useState } from "react";
import { useLocation, useSearchParams } from "react-router-dom";

export function useRuntimeImageFilters() {
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const appliedSearch = params.get("imageSearch") ?? "";
  const status = params.get("imageStatus");
  const filter = status === "enabled" || status === "disabled" ? status : "all";
  const [draft, setDraft] = useState({ key: location.key, value: appliedSearch });
  useEffect(() => setDraft({ key: location.key, value: appliedSearch }), [location.key, appliedSearch]);
  const search = draft.key === location.key ? draft.value : appliedSearch;
  const apply = (value = search, nextFilter = filter) => {
    const next = new URLSearchParams(params);
    if (value.trim()) next.set("imageSearch", value.trim());
    else next.delete("imageSearch");
    if (nextFilter !== "all") next.set("imageStatus", nextFilter);
    else next.delete("imageStatus");
    if (next.toString() !== params.toString()) setParams(next, { replace: true });
    else setDraft({ key: location.key, value: value.trim() });
  };
  return {
    search, appliedSearch, filter, apply,
    setSearch: (value: string) => setDraft({ key: location.key, value }),
    setFilter: (value: string) => apply(search, value),
    clear: () => apply("", "all"),
  };
}
