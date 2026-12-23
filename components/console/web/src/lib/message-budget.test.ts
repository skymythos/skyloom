import { describe, expect, it } from "vitest";
import { AUTHORING_MESSAGE_MAX_BYTES, CHAT_MESSAGE_MAX_BYTES, messageByteLength, messageByteLimit } from "./message-budget";

describe("message-budget", () => {
  it("keeps ordinary chat at 32 KiB and gives authoring a bounded independent budget", () => {
    expect(messageByteLimit(false)).toBe(CHAT_MESSAGE_MAX_BYTES);
    expect(messageByteLimit(true)).toBe(AUTHORING_MESSAGE_MAX_BYTES);
    expect(AUTHORING_MESSAGE_MAX_BYTES).toBe(4 << 20);
    expect(messageByteLength("编写")).toBe(6);
  });
});
