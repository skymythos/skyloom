import { describe, expect, it } from "vitest";
import { formatDisplayVersion } from "./format-version";

describe("formatDisplayVersion", () => {
  it("shortens long 0.0.0-saved sha256 versions while preserving semver tags", () => {
    expect(formatDisplayVersion(undefined)).toBe("");
    expect(formatDisplayVersion("1.2.3")).toBe("1.2.3");
    expect(formatDisplayVersion("0.0.0-save.1")).toBe("0.0.0-save.1");
    expect(
      formatDisplayVersion("0.0.0-saved.0f46b3e1a2c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0"),
    ).toBe("0.0.0-saved.0f46b3e1a2c4");
  });
});
