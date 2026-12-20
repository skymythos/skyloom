const entrySelector = "script[type='module'][src]";

function consoleEntryAsset(documentValue: Document) {
	return documentValue.querySelector<HTMLScriptElement>(entrySelector)?.getAttribute("src") ?? "";
}

export function consoleEntryAssetFromHTML(html: string) {
	return consoleEntryAsset(new DOMParser().parseFromString(html, "text/html"));
}

export async function checkConsoleVersion(fetchImpl: typeof fetch = fetch, reload: () => void = () => window.location.reload()) {
	const current = consoleEntryAsset(document);
	if (!current) return false;
	const response = await fetchImpl("/", { cache: "no-store", credentials: "same-origin", headers: { "Cache-Control": "no-cache" } });
	if (!response.ok) return false;
	const latest = consoleEntryAssetFromHTML(await response.text());
	if (!latest || latest === current) return false;
	reload();
	return true;
}

export function startConsoleVersionGuard(intervalMs = 5 * 60_000) {
	let checking = false;
	const check = () => {
		if (checking) return;
		if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
		if (typeof navigator !== "undefined" && navigator.onLine === false) return;
		checking = true;
		void checkConsoleVersion().catch(() => undefined).finally(() => { checking = false; });
	};
	const onVisibility = () => { if (document.visibilityState === "visible") check(); };
	window.addEventListener("focus", check);
	document.addEventListener("visibilitychange", onVisibility);
	const timer = window.setInterval(check, intervalMs);
	check();
	return () => {
		window.removeEventListener("focus", check);
		document.removeEventListener("visibilitychange", onVisibility);
		window.clearInterval(timer);
	};
}
