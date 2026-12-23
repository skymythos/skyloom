import { describe, expect, it } from "vitest";
import { employeeCreationHref, employeeCreationReturn, createdEmployeeReturn } from "./employee-creation-return";
describe("Employee创建返回正式编排", () => {
  it.each([
    "/w/ws/worknodes?create=1",
    "/w/ws/flows?create=1",
    "/w/ws/marketplace/flows?create=1",
    "/w/ws/agents/flows/weather",
    "/w/ws/flows/report?mode=edit",
    "/w/ws/marketplace/worknodes?create=1",
  ])("保留来源与原步骤 %s", (path) => {
    const creation = new URL(employeeCreationHref("ws", path, "s2"), "https://fusion.invalid");
    const address = employeeCreationReturn("ws", creation.searchParams)!;
    expect(address).toContain(path);
    expect(new URL(address, "https://fusion.invalid").searchParams.get("employeeTarget")).toBe("s2");
    const complete = new URL(createdEmployeeReturn("ws", creation.searchParams, "employee", 7)!, "https://fusion.invalid");
    expect(complete.searchParams.get("createdEmployee")).toBe("employee");
    expect(complete.searchParams.get("createdEmployeeRevision")).toBe("7");
  });
  it.each([
    "https://other.test/w/ws/worknodes?create=1",
    "//other.test/w/ws/worknodes",
    "/w/other/worknodes",
    "/w/ws/../../worknodes",
    "/w/ws/my-ai",
    "/w/ws/worknodes\\evil",
  ])("拒绝外站跨工作区和非编辑来源 %s", (returnTo) => {
    expect(employeeCreationReturn("ws", new URLSearchParams({ returnTo }))).toBeNull();
  });
  it("再次创建时清除旧完成标记，仅保留当前来源", () => {
    const route = new URL(
      employeeCreationHref("ws", "/w/ws/worknodes?create=1&createdEmployee=old&createdEmployeeRevision=1&employeeTarget=old", "new"),
      "https://fusion.invalid",
    );
    const address = employeeCreationReturn("ws", route.searchParams)!;
    expect(address).not.toContain("createdEmployee");
    expect(address).toContain("employeeTarget=new");
  });
});
