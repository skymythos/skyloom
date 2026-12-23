import { useEffect, useRef } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate } from "react-router-dom";
import { useAllowSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { AUTH_ME_QUERY_KEY, getCurrentIdentity } from "./auth-api";
import { classifyError, registerUnauthorizedFeedbackGate } from "./query-feedback";
import type { AuthIdentity } from "./types";

const AUTH_ME_KEY = AUTH_ME_QUERY_KEY;
const EXEMPT_ROUTE_PATTERN = /^(?:\/login(?:\/|$)|\/o\/[^/]+\/login(?:\/|$)|\/auth\/|\/oauth\/|\/oidc\/|\/invite\/)/;
const IGNORED_ENDPOINT_PATTERN = /^(?:\/api\/v1\/auth\/me(?:[/?#]|$)|\/auth\/(?:login|logout|setup|enterprise)(?:[/?#]|$))/;

type ClientExpirationState = {
  inFlight: Promise<void> | null;
  pendingFeedback: Array<() => void>;
  recentlyExpiredUntil: number;
};

const listeners = new Set<() => void>();
const clientStates = new WeakMap<QueryClient, ClientExpirationState>();

function getClientState(queryClient: QueryClient): ClientExpirationState {
  let state = clientStates.get(queryClient);
  if (!state) {
    state = { inFlight: null, pendingFeedback: [], recentlyExpiredUntil: 0 };
    clientStates.set(queryClient, state);
  }
  return state;
}

function isAuthMeKey(queryKey: readonly unknown[]): boolean {
  return queryKey[0] === "auth" && queryKey[1] === "me";
}

function endpointPath(url?: string): string {
  if (!url) return "";
  try {
    return new URL(url, "https://fusion.invalid").pathname;
  } catch {
    return "";
  }
}

/** 根据当前路由构造登录跳转地址，保留路径、查询参数与锚点。 */
export function buildLoginRedirectHref(location: { pathname: string; search?: string; hash?: string }): string {
  const target = `${location.pathname}${location.search ?? ""}${location.hash ?? ""}`;
  return target === "/" ? "/login" : `/login?next=${encodeURIComponent(target)}`;
}

/** 传输层在收到 HTTP 401 或用户级会话撤销信号时调用，触发当前页面复验会话。 */
export function notifySessionUnauthorized(url?: string): void {
  const path = endpointPath(url);
  if (path && IGNORED_ENDPOINT_PATTERN.test(path)) return;
  for (const listener of [...listeners]) listener();
}

async function checkSessionExpired(queryClient: QueryClient): Promise<boolean> {
  const authQuery = queryClient.getQueryCache().find({ queryKey: AUTH_ME_KEY, exact: true });
  if (authQuery?.isActive()) {
    await queryClient.refetchQueries({ queryKey: AUTH_ME_KEY, exact: true });
    const state = queryClient.getQueryState(AUTH_ME_KEY);
    return state?.status === "error" && classifyError(state.error) === "unauthorized";
  }
  try {
    await queryClient.fetchQuery({ queryKey: AUTH_ME_KEY, queryFn: getCurrentIdentity, staleTime: 0, retry: false });
    return false;
  } catch (error) {
    return classifyError(error) === "unauthorized";
  }
}

type RedirectTarget = {
  location: { pathname: string; search: string; hash: string };
  navigate: ReturnType<typeof useNavigate>;
  allowNavigation: (action: () => void) => void;
};

async function verifySessionExpiration(queryClient: QueryClient, getTarget: () => RedirectTarget): Promise<void> {
  if (EXEMPT_ROUTE_PATTERN.test(getTarget().location.pathname)) return;
  const state = getClientState(queryClient);
  if (state.inFlight) return state.inFlight;

  const run = (async () => {
    const previousUserId = queryClient.getQueryData<AuthIdentity>(AUTH_ME_KEY)?.userId;
    if (!(await checkSessionExpired(queryClient))) {
      for (const callback of state.pendingFeedback.splice(0)) callback();
      return;
    }

    state.pendingFeedback.length = 0;
    state.recentlyExpiredUntil = Date.now() + 2_000;
    if (previousUserId) void import("./local-chat-store/client").then(({ purgeLocalChatStore }) => purgeLocalChatStore(previousUserId));
    const isNotAuthMe = (query: { queryKey: readonly unknown[] }) => !isAuthMeKey(query.queryKey);
    void queryClient.cancelQueries({ predicate: isNotAuthMe });
    queryClient.removeQueries({ predicate: isNotAuthMe });
    void import("../components/ui/sonner").then(({ toast }) => { toast.dismiss(); });

    const target = getTarget();
    if (!EXEMPT_ROUTE_PATTERN.test(target.location.pathname)) {
      target.allowNavigation(() => {
        target.navigate(buildLoginRedirectHref(target.location), { replace: true });
      });
    }
  })();

  state.inFlight = run;
  try {
    await run;
  } finally {
    if (state.inFlight === run) state.inFlight = null;
  }
}

/** 监听运行期 401 信号，经 /api/v1/auth/me 单飞确认过期后清理作用域状态并跳回登录页。 */
export function useSessionExpirationRedirect(): void {
  const queryClient = useQueryClient();
  const location = useLocation();
  const navigate = useNavigate();
  const allowNavigation = useAllowSettingsDraftNavigation();
  const targetRef = useRef<RedirectTarget>({ location, navigate, allowNavigation });
  targetRef.current = { location, navigate, allowNavigation };

  useEffect(() => {
    const trigger = () => {
      void verifySessionExpiration(queryClient, () => targetRef.current);
    };
    listeners.add(trigger);
    const unregisterGate = registerUnauthorizedFeedbackGate((deliver) => {
      const state = getClientState(queryClient);
      if (state.inFlight) {
        state.pendingFeedback.push(deliver);
        return true;
      }
      if (Date.now() < state.recentlyExpiredUntil) {
        return true;
      }
      if (!EXEMPT_ROUTE_PATTERN.test(targetRef.current.location.pathname)) {
        state.pendingFeedback.push(deliver);
        trigger();
        return true;
      }
      return false;
    });
    const unsubscribeQueries = queryClient.getQueryCache().subscribe((event) => {
      if (event.type === "updated" && isAuthMeKey(event.query.queryKey) && event.query.state.status === "success") {
        getClientState(queryClient).recentlyExpiredUntil = 0;
        return;
      }
      if (event.type === "updated" && event.action.type === "error" && !isAuthMeKey(event.query.queryKey) && classifyError(event.action.error) === "unauthorized") {
        trigger();
      }
    });
    const unsubscribeMutations = queryClient.getMutationCache().subscribe((event) => {
      if (event.type === "updated" && event.action.type === "error" && classifyError(event.action.error) === "unauthorized") {
        trigger();
      }
    });
    return () => {
      listeners.delete(trigger);
      unregisterGate();
      unsubscribeQueries();
      unsubscribeMutations();
    };
  }, [queryClient]);
}

/** 在应用根路由树内挂载会话过期重定向守卫。 */
export function SessionExpirationGuard(): null {
  useSessionExpirationRedirect();
  return null;
}
