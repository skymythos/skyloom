// @vitest-environment jsdom

import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { EnvironmentBindingSelect, type ArtifactConfigurationBinding, type EnvironmentArtifactCandidate } from "./environment-binding-select";
import { listArtifactEnvironmentTemplateReleases, listLogicalEnvironments } from "../lib/environment-config-api";

vi.mock("../lib/environment-config-api", () => ({
  listLogicalEnvironments: vi.fn().mockRejectedValue(new Error("environment unavailable")),
  listArtifactEnvironmentTemplateReleases: vi.fn().mockRejectedValue(new Error("release unavailable")),
}));

afterEach(() => { cleanup(); vi.clearAllMocks(); });

const candidates: EnvironmentArtifactCandidate[] = [
  { kind: "mcp", id: "mcp-a", version: "2.0.0", label: "Catalog MCP" },
  { kind: "skill", id: "skill-a", version: "3.0.0", label: "Catalog Skill" },
];
function Fixture({ initial, values = candidates, requiredCandidates = false, mode = "runtime", disabled = false }: { initial?: ArtifactConfigurationBinding; values?: EnvironmentArtifactCandidate[]; requiredCandidates?: boolean; mode?: "runtime" | "install"; disabled?: boolean }) {
  const [value, setValue] = useState<ArtifactConfigurationBinding | undefined>(initial);
  return <><EnvironmentBindingSelect workspaceId="workspace-a" candidates={values} value={value} onChange={setValue} requiredCandidates={requiredCandidates} mode={mode} disabled={disabled} /><output data-testid="binding">{JSON.stringify(value)}</output></>;
}
const binding = () => JSON.parse(screen.getByTestId("binding").textContent || "null") as ArtifactConfigurationBinding | null;

function expectNoVersionSelectors() {
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(listLogicalEnvironments).not.toHaveBeenCalled();
  expect(listArtifactEnvironmentTemplateReleases).not.toHaveBeenCalled();
}

describe("EnvironmentBindingSelect", () => {
  it("安装 MCP 直接使用当前内容和个人参数，不读取环境或发布列表", async () => {
    const user = userEvent.setup();
    render(<Fixture mode="install" values={[candidates[0]]} />);
    expect(screen.getByText("安装 Skill 和 MCP")).toBeTruthy();
    expect(screen.queryByRole("checkbox", { name: "使用个人参数" })).toBeNull();
    await user.click(screen.getByRole("checkbox", { name: "绑定 Catalog MCP" }));
    expect(binding()).toEqual({ environmentId: "default", artifacts: [{ kind: "mcp", id: "mcp-a", version: "current", templateVersion: "current" }] });
    expect(screen.queryByText(/v2\.0\.0|发布|版本/)).toBeNull();
    expectNoVersionSelectors();
  });

  it("安装 Skill 使用真正的保存快照，直接安装包而不选择资源版本", async () => {
    const user = userEvent.setup();
    render(<Fixture mode="install" values={[candidates[1]]} />);
    await user.click(screen.getByRole("checkbox", { name: "绑定 Catalog Skill" }));
    expect(binding()).toEqual({ environmentId: "default", artifacts: [{ kind: "skill", id: "skill-a", version: "3.0.0", templateVersion: "" }] });
    expect(screen.queryByRole("alert")).toBeNull();
    expectNoVersionSelectors();
  });

  it("运行时选个人参数后隐式使用 default，多个资源不再要求选择配置版本", async () => {
    const user = userEvent.setup();
    render(<Fixture />);
    await user.click(screen.getByRole("checkbox", { name: "使用个人参数" }));
    await user.click(screen.getByRole("checkbox", { name: "绑定 Catalog MCP" }));
    await user.click(screen.getByRole("checkbox", { name: "绑定 Catalog Skill" }));
    expect(binding()).toEqual({ environmentId: "default", artifacts: [
      { kind: "mcp", id: "mcp-a", version: "current", templateVersion: "current" },
      { kind: "skill", id: "skill-a", version: "3.0.0", templateVersion: "current" },
    ] });
    expectNoVersionSelectors();
    await user.click(screen.getByRole("checkbox", { name: "使用个人参数" }));
    expect(binding()).toBeNull();
  });

  it("必选 Agent 只绑定当前保存快照，旧环境配置自动转为个人参数", async () => {
    const agent = { kind: "agent" as const, id: "agent-a", version: "0.0.0-saved.abc", label: "审查员" };
    render(<Fixture values={[agent]} requiredCandidates initial={{ environmentId: "development", artifacts: [{ kind: "agent", id: agent.id, version: "1.0.0", templateVersion: "1.2.0" }] }} />);
    await waitFor(() => expect(binding()).toEqual({ environmentId: "default", artifacts: [{ kind: "agent", id: agent.id, version: agent.version, templateVersion: "current" }] }));
    expect(screen.getByRole("checkbox", { name: "绑定 审查员" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("checkbox", { name: "绑定 审查员" }).hasAttribute("disabled")).toBe(true);
    expectNoVersionSelectors();
  });

  it("缺少真正保存快照时不生成可用引用，同资源候选只出现一次", async () => {
    const user = userEvent.setup();
    render(<Fixture mode="install" values={[candidates[1], { ...candidates[1], version: "3.1.0" }, { kind: "skill", id: "incomplete", version: "", label: "未完成草稿" }]} />);
    expect(screen.queryByRole("checkbox", { name: "绑定 未完成草稿" })).toBeNull();
    expect(screen.getAllByRole("checkbox", { name: "绑定 Catalog Skill" })).toHaveLength(1);
    await user.click(screen.getByRole("checkbox", { name: "绑定 Catalog Skill" }));
    expect(binding()?.artifacts[0].version).toBe("3.1.0");
  });

  it("冻结状态不改写旧运行快照，禁用全部修改入口", () => {
    const initial = { environmentId: "previous", artifacts: [{ kind: "skill" as const, id: "skill-a", version: "2.0.0", templateVersion: "1.0.0" }] };
    render(<Fixture initial={initial} disabled />);
    expect(binding()).toEqual(initial);
    expect(screen.getByRole("checkbox", { name: "使用个人参数" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("checkbox", { name: "绑定 Catalog Skill" }).hasAttribute("disabled")).toBe(true);
    expectNoVersionSelectors();
  });
});
