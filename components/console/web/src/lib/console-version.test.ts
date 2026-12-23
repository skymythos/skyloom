// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import { checkConsoleVersion, consoleEntryAssetFromHTML } from "./console-version";

describe("Console version guard", () => {
	afterEach(() => { document.head.innerHTML = ""; });

	it("extracts the Vite module entry from deployment HTML", () => {
		expect(consoleEntryAssetFromHTML('<script type="module" crossorigin src="/assets/index-New123.js"></script>')).toBe("/assets/index-New123.js");
	});

	it("reloads an open tab when the deployed entry asset changes", async () => {
		document.head.innerHTML = '<script type="module" src="/assets/index-Old123.js"></script>';
		const fetchImpl = vi.fn().mockResolvedValue(new Response('<script type="module" src="/assets/index-New123.js"></script>', { status: 200 }));
		const reload = vi.fn();

		await expect(checkConsoleVersion(fetchImpl, reload)).resolves.toBe(true);
		expect(fetchImpl).toHaveBeenCalledWith("/", expect.objectContaining({ cache: "no-store", credentials: "same-origin" }));
		expect(reload).toHaveBeenCalledOnce();
	});

	it("keeps the current page when the entry asset is unchanged", async () => {
		document.head.innerHTML = '<script type="module" src="/assets/index-Same123.js"></script>';
		const fetchImpl = vi.fn().mockResolvedValue(new Response('<script type="module" src="/assets/index-Same123.js"></script>', { status: 200 }));
		const reload = vi.fn();

		await expect(checkConsoleVersion(fetchImpl, reload)).resolves.toBe(false);
		expect(reload).not.toHaveBeenCalled();
	});
});
