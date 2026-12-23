type BrowserStorage = "localStorage" | "sessionStorage";

/** 浏览器策略可能在取得 Storage 对象时就抛错；偏好读取失败按未保存处理。 */
export function readBrowserStorage(storage: BrowserStorage, key: string): string | null {
  try {
    return typeof window === "undefined" ? null : window[storage].getItem(key);
  } catch { return null; }
}

/** 返回是否持久化成功；业务请求与草稿仍由调用方维护，不能据此重发请求。 */
export function writeBrowserStorage(storage: BrowserStorage, key: string, value: string | null): boolean {
  try {
    if (typeof window === "undefined") return false;
    if (value === null) window[storage].removeItem(key);
    else window[storage].setItem(key, value);
    return true;
  } catch { return false; }
}
