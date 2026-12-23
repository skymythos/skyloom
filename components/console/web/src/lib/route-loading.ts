import { lazy, type ComponentType, type LazyExoticComponent } from "react";

const pending = new Set<Promise<unknown>>();
const listeners = new Set<() => void>();
let notificationQueued = false;
function notify() {
  if (notificationQueued) return;
  notificationQueued = true;
  queueMicrotask(() => { notificationQueued = false; listeners.forEach(listener => listener()); });
}
function track<T>(request: Promise<T>): Promise<T> {
  pending.add(request); notify();
  void request.finally(() => { pending.delete(request); notify(); }).catch(() => undefined);
  return request;
}
export const routeLoadingStore = {
  subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener); }; },
  snapshot: () => pending.size,
};

type RoutePreloader = (pathname: string, search?: string) => number;
let registeredRoutePreloader: RoutePreloader | null = null;

/** 由 app 路由表注册，供外壳与导航在不反向静态依赖 app.tsx 的前提下按路径预加载路由模块。 */
export function registerRoutePreloader(preloader: RoutePreloader) {
  registeredRoutePreloader = preloader;
}

export function preloadRoute(to: string): number {
  if (!registeredRoutePreloader || !to.startsWith("/")) return 0;
  const hashIndex = to.indexOf("#");
  const clean = hashIndex >= 0 ? to.slice(0, hashIndex) : to;
  const queryIndex = clean.indexOf("?");
  const pathname = queryIndex >= 0 ? clean.slice(0, queryIndex) : clean;
  const search = queryIndex >= 0 ? clean.slice(queryIndex) : "";
  return registeredRoutePreloader(pathname, search);
}

export type PreloadableLazyComponent<T extends ComponentType<any>> = LazyExoticComponent<T> & {
  preload: () => Promise<void>;
};

/** 跟踪实际路由模块的加载，供外壳显示非阻塞状态。 */
export function lazyRoute<T extends ComponentType<any>>(loader: () => Promise<{ default: T }>): PreloadableLazyComponent<T> {
  let request: ReturnType<typeof loader> | undefined;
  const load = () => request ??= loader().catch(error => { request = undefined; throw error; });
  return Object.assign(lazy(() => track(load())), {
    preload: () => load().then(() => undefined, () => undefined),
  });
}
