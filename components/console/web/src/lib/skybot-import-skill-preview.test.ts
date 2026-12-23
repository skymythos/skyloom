import { describe, expect, it } from "vitest";
import { openLocalSkillArchive } from "./skybot-import-skill-preview";

const goArchive = "UEsDBBQACAAIAAAAIQAAAAAAAAAAAAAAAAAIAAkAU0tJTEwubWRVVAUAAQCmzhIARAC7/y0tLQpuYW1lOiByZXZpZXcKZGVzY3JpcHRpb246IEZha2Ugc2hhcmVkIHJldmlldwotLS0KUmV2aWV3IGZpeHR1cmUKAwBQSwcI0JiKxEsAAABEAAAAUEsBAhQDFAAIAAgAAAAhANCYisRLAAAARAAAAAgACQAAAAAAAAAAAKSBAAAAAFNLSUxMLm1kVVQFAAEAps4SUEsFBgAAAAABAAEAPwAAAIoAAAAAAA==";
const bytes = () => Buffer.from(goArchive, "base64");
const open = (value: Buffer) => openLocalSkillArchive(value.toString("base64"));
describe("Skill archive preview", () => {
  it("reads the real Go deflate descriptor archive", async () => {
    const archive = openLocalSkillArchive(goArchive);
    expect(archive.files.map(file => file.path)).toEqual(["SKILL.md"]);
    expect(await archive.readText("SKILL.md")).toEqual({ status: "text", text: expect.stringContaining("Review fixture") });
  });
  it("reads stored Chinese, deflated additional content and identifies binary and large files", async () => {
    const archive = openLocalSkillArchive("UEsDBBQAAAAAAPBgdF037QlaBgAAAAYAAAAIAAAAU0tJTEwubWTkuK3mlodQSwMEFAAAAAgA8GB0XTXHnsoHAAAABQAAABMAAAByZWZlcmVuY2VzL2d1aWRlLm1kSy/NTEkFAFBLAwQUAAAAAADwYHRdcv3bbAIAAAACAAAABgAAAGJpbmFyeQD/UEsDBBQAAAAIAPBgdF2moMdMDQIAAAEACAAFAAAAbGFyZ2XtwYEAAAAAwyDt4R/hAlUBAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAHANQSwECFAMUAAAAAADwYHRdN+0JWgYAAAAGAAAACAAAAAAAAAAAAAAAgAEAAAAAU0tJTEwubWRQSwECFAMUAAAACADwYHRdNceeygcAAAAFAAAAEwAAAAAAAAAAAAAAgAEsAAAAcmVmZXJlbmNlcy9ndWlkZS5tZFBLAQIUAxQAAAAAAPBgdF1y/dtsAgAAAAIAAAAGAAAAAAAAAAAAAACAAWQAAABiaW5hcnlQSwECFAMUAAAACADwYHRdpqDHTA0CAAABAAgABQAAAAAAAAAAAAAAgAGKAAAAbGFyZ2VQSwUGAAAAAAQABADeAAAAugIAAAAA");
    expect(await archive.readText("SKILL.md")).toEqual({ status: "text", text: "中文" });
    expect(await archive.readText("references/guide.md")).toEqual({ status: "text", text: "guide" });
    expect(await archive.readText("binary")).toEqual({ status: "binary" });
    expect(await archive.readText("large")).toEqual({ status: "too-large" });
  });
  it("rejects truncation, encryption, path traversal and inconsistent local headers", () => {
    const original = bytes();
    expect(() => open(original.subarray(0, original.length - 1))).toThrow();
    const encrypted = bytes(); encrypted.writeUInt16LE(1, 6); expect(() => open(encrypted)).toThrow();
    const path = bytes(); path.write("../bad!!", 30); expect(() => open(path)).toThrow();
    const method = bytes(); method.writeUInt16LE(0, 8); expect(() => open(method)).toThrow();
  });
  it("rejects duplicate paths and symlinks", () => {
    expect(() => openLocalSkillArchive("UEsDBBQAAAAAAPpgdF2379yDAQAAAAEAAAABAAAAeDFQSwMEFAAAAAAA+mB0XQ2+1RoBAAAAAQAAAAEAAAB4MlBLAQIUAxQAAAAAAPpgdF2379yDAQAAAAEAAAABAAAAAAAAAAAAAACAAQAAAAB4UEsBAhQDFAAAAAAA+mB0XQ2+1RoBAAAAAQAAAAEAAAAAAAAAAAAAAIABIAAAAHhQSwUGAAAAAAIAAgBeAAAAQAAAAAAA")).toThrow();
    expect(() => openLocalSkillArchive("UEsDBBQAAAAAAAAAIQD8L29GBgAAAAYAAAAEAAAAbGlua3RhcmdldFBLAQIUAxQAAAAAAAAAIQD8L29GBgAAAAYAAAAEAAAAAAAAAAAAAAD/oQAAAABsaW5rUEsFBgAAAAABAAEAMgAAACgAAAAAAA==")).toThrow();
  });
  it("rejects files used as directory prefixes", () => {
    expect(() => openLocalSkillArchive("UEsDBBQAAAAAAKtidF0QNp+MBAAAAAQAAAABAAAAYWZpbGVQSwMEFAAAAAAAq2J0XSA1WNkFAAAABQAAAAcAAABhL2NoaWxkb3RoZXJQSwECFAMUAAAAAACrYnRdEDafjAQAAAAEAAAAAQAAAAAAAAAAAAAAgAEAAAAAYVBLAQIUAxQAAAAAAKtidF0gNVjZBQAAAAUAAAAHAAAAAAAAAAAAAACAASMAAABhL2NoaWxkUEsFBgAAAAACAAIAZAAAAE0AAAAAAA==")).toThrow();
  });
  it("rejects CRC corruption and forged size", async () => {
    const corrupt = bytes(); const cd = corrupt.readUInt32LE(corrupt.length - 6); corrupt.writeUInt32LE(0, cd + 16);
    expect(() => open(corrupt)).toThrow();
    const forged = bytes(); const directory = forged.readUInt32LE(forged.length - 6); forged.writeUInt32LE(1, directory + 24); forged.writeUInt32LE(1, directory - 4);
    await expect(open(forged).readText("SKILL.md")).rejects.toThrow();
  });
});
