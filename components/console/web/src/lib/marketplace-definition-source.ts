import { LocalizedError } from "./i18n-errors";
export const marketplaceDefinitionMaxBytes = 2 * 1024 * 1024;

/** 读取用户明确指定的 HTTPS 定义，不附带平台 Cookie；读取失败不创建资产。 */
export async function readMarketplaceDefinitionURL(value: string): Promise<string> {
  let url: URL;
  try { url = new URL(value.trim()); } catch { throw new LocalizedError("catalog.marketplaceDefinitionSource.enterAValidHttpsDefinitionUrl"); }
  if (url.protocol !== "https:" || url.username || url.password || url.hash) throw new LocalizedError("catalog.marketplaceDefinitionSource.theDefinitionMustUseAnHttpsUrlWithoutCredentials");
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 15000);
  try {
    const response = await fetch(url.href, { credentials: "omit", referrerPolicy: "no-referrer", redirect: "error", signal: abort.signal, headers: { Accept: "application/yaml, application/json, text/plain" } });
    if (!response.ok) throw new LocalizedError("catalog.marketplaceDefinitionSource.unableToLoadTheDefinitionHttpYouCanImport", { value0: response.status });
    if (Number(response.headers.get("Content-Length")) > marketplaceDefinitionMaxBytes) { await response.body?.cancel(); throw new LocalizedError("catalog.marketplaceDefinitionSource.definitionFilesMustNotExceed2Mb"); }
    if (!response.body) throw new LocalizedError("catalog.marketplaceDefinitionSource.theDefinitionUrlReturnedNoContent");
    const reader = response.body.getReader();
    const chunks: Uint8Array[] = [];
    let size = 0;
    try {
      for (;;) {
        const { done, value: chunk } = await reader.read();
        if (done) break;
        size += chunk.byteLength;
        if (size > marketplaceDefinitionMaxBytes) { await reader.cancel(); throw new LocalizedError("catalog.marketplaceDefinitionSource.definitionFilesMustNotExceed2Mb"); }
        chunks.push(chunk);
      }
    } finally { reader.releaseLock(); }
    const bytes = new Uint8Array(size);
    let offset = 0;
    for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
    return new TextDecoder().decode(bytes);
  } catch (error) {
    if (abort.signal.aborted) throw new LocalizedError("catalog.marketplaceDefinitionSource.loadingTheDefinitionTimedOutRetryOrImportA");
    if (error instanceof TypeError) throw new LocalizedError("catalog.marketplaceDefinitionSource.unableToLoadTheDefinitionUrlCheckCrossOrigin");
    throw error;
  } finally { clearTimeout(timer); }
}
