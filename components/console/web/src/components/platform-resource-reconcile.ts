import { useEffect, useMemo } from "react";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { HTTPClientError } from "../lib/http-error";
import { LocalizedError } from "../lib/i18n-errors";
import { projectResourceSpec } from "./platform-resource-spec";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";

type Attempt = { name: string; scope: string; revision: number; digest: string; owner: string };
type Definition = { name: string; workspaceId?: string; createdBy?: string; scope?: string; draft?: { revision: number; spec: unknown } };
function canonical(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;
  if (value && typeof value === "object") return `{${Object.entries(value).filter(([, v]) => v !== undefined).sort(([a], [b]) => a.localeCompare(b)).map(([key, v]) => `${JSON.stringify(key)}:${canonical(v)}`).join(",")}}`;
  return JSON.stringify(value);
}
async function digest(value: unknown) {
  const bytes = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(canonical(value)));
  return Array.from(new Uint8Array(bytes), value => value.toString(16).padStart(2, "0")).join("");
}
function read(key: string): Attempt | undefined {
  try {
    const value = JSON.parse(sessionStorage.getItem(key) ?? "null");
    return value && typeof value.name === "string" && typeof value.scope === "string" && typeof value.owner === "string" && typeof value.revision === "number" && typeof value.digest === "string" ? value : undefined;
  } catch { return undefined; }
}
/** 只保存提交快照的摘要；服务端状态必须与该快照和用户身份全部匹配。 */
export function useResourceAttempt(props: PlatformResourceFormProps, owner: string | undefined) {
  const scope = useClientDraftScope(props.workspaceId);
  const key = `fusion:task-create:${JSON.stringify([scope.userId, props.workspaceId, props.draftId, props.kind, props.revision])}`;
  const current = scope.capture();
  const memory = useMemo(() => ({ current: read(key) }), [key]);
  useEffect(() => {
    scope.onClear(() => {
      const prefix = `fusion:task-create:${JSON.stringify([scope.userId, props.workspaceId]).slice(0, -1)},`;
      try { for (let index = sessionStorage.length - 1; index >= 0; index--) { const item = sessionStorage.key(index); if (item?.startsWith(prefix)) sessionStorage.removeItem(item); } } catch { /* 存储不可用 */ }
    });
  }, [scope, props.workspaceId]);
  const hasAttempt = !!owner && owner === scope.userId && memory.current?.owner === owner && memory.current.revision === props.revision;
  const matches = async (name: string, visibility: string, spec: unknown) => {
    const attempt = memory.current;
    return !!attempt && !!owner && current() && scope.userId === owner && attempt.owner === owner && attempt.revision === props.revision && attempt.name === name && attempt.scope === visibility && attempt.digest === await digest(spec);
  };
  const record = async (name: string, visibility: string, spec: unknown) => {
    if (!owner || scope.userId !== owner || !current()) throw new Error("resource_creation_scope_changed");
    const attempt = { name, scope: visibility, revision: props.revision, owner, digest: await digest(spec) };
    if (!current()) throw new Error("resource_creation_scope_changed");
    memory.current = attempt;
    try { sessionStorage.setItem(key, JSON.stringify(attempt)); } catch { /* 仅保留当前页面的内存快照 */ }
  };
  const reconcile = async (name: string, visibility: string, spec: unknown, load: () => Promise<Definition | undefined>) => {
    if (!await matches(name, visibility, spec)) throw new LocalizedError("marketCreate.retryConflict");
    let actual: Definition | undefined;
    try { actual = await load(); } catch (error) { if (error instanceof HTTPClientError && error.status === 404) return false; throw error; }
    if (!actual) return false;
    if (!current() || actual.name !== name || actual.workspaceId !== props.workspaceId || actual.createdBy !== owner || actual.scope !== visibility || actual.draft?.revision !== 1 || await digest(projectResourceSpec(props.kind === "flow" ? "flow" : "worknode", actual.draft.spec)) !== memory.current?.digest) throw new LocalizedError("marketCreate.retryConflict");
    return true;
  };
  const clear = () => { memory.current = undefined; try { sessionStorage.removeItem(key); } catch { /* 存储不可用 */ } };
  return { hasAttempt, matches, record, reconcile, clear };
}
