// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import type { Capability } from "../lib/types";
import { ChatPromptInput } from "./chat-prompt-input";

const skills: Capability[] = [
  {
    id: "skill-deploy",
    kind: "skill",
    scope: "workspace_private",
    name: "deploy-review",
    displayName: "部署审查",
    owner: "platform",
    releases: [
      {
        version: "2.0.0",
        sha256: "sha",
        manifestSha256: "manifest",
        size: 1,
        publishedAt: "2026-09-09T00:00:00Z",
        manifest: {
          apiVersion: "v1",
          kind: "skill",
          name: "deploy-review",
          owner: "platform",
          version: "2.0.0",
          raw: "description: 在发布前审查部署风险",
        },
      },
    ],
    tags: { latest: "2.0.0" },
    tagRevision: 1,
  },
];

const agents = [
  { agentAssetId: "agent-review-public", releaseVersion: "1.0.0", displayName: "小林", description: "代码审查", scope: "公开" },
  { agentAssetId: "agent-review-workspace", releaseVersion: "2.0.0", displayName: "小林", description: "安全审查", scope: "Workspace" },
];

function ControlledPrompt({
  value: initialValue = "",
  onChange,
  ...props
}: React.ComponentProps<typeof ChatPromptInput>) {
  const [value, setValue] = useState(initialValue);
  return (
    <ChatPromptInput
      {...props}
      value={value}
      onChange={(next) => {
        setValue(next);
        onChange(next);
      }}
    />
  );
}

function renderInput(
  overrides: Partial<React.ComponentProps<typeof ChatPromptInput>> = {},
) {
  const onChange = overrides.onChange ?? vi.fn();
  const onSubmit = overrides.onSubmit ?? vi.fn();
  const onAddSkill = overrides.onAddSkill ?? vi.fn();
  const result = render(
    <ControlledPrompt
      value=""
      onChange={onChange}
      onSubmit={onSubmit}
      skills={skills}
      loading={false}
      failed={false}
      skillReferences={[]}
      onAddSkill={onAddSkill}
      ariaLabel="向 Agent Bot 提问"
      canClean
      {...overrides}
    />,
  );
  return { ...result, onChange, onSubmit, onAddSkill };
}

afterEach(cleanup);

describe("ChatPromptInput", () => {
  it("保存后直接引用最新内部快照，草稿的版本字段不充当运行锁", async () => {
    const user = userEvent.setup();
    const draft = { displayName: "当前审查", revision: 2, updatedAt: "", manifest: { ...skills[0].releases[0].manifest, raw: "description: 当前保存的审查说明", version: "9.0.0" } };
    const release = { ...skills[0].releases[0], version: "0.0.2", manifest: { ...draft.manifest, version: "0.0.2" } };
    const { onAddSkill } = renderInput({ skills: [{ ...skills[0], scope: "workspace_private", releases: [release], tags: { latest: "0.0.2" }, draft }] });
    await user.type(screen.getByRole("textbox", { name: "向 Agent Bot 提问" }), "/当前");
    const option = screen.getByRole("option", { name: /当前审查.*工作区/ });
    expect(option.textContent).toContain("当前保存的审查说明");
    expect(option.textContent).not.toContain("0.0.2");
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "向 Agent Bot 提问" }));
    expect(option.getAttribute("aria-disabled")).not.toBe("true");
    await user.keyboard("{ArrowDown}{Enter}");
    expect(onAddSkill).toHaveBeenCalledExactlyOnceWith({ capabilityId: skills[0].id, releaseVersion: "0.0.2" });
  });

  it("尚未形成有效快照的 Skill 草稿不会伪装为可运行资源", async () => {
    const user = userEvent.setup();
    const { onAddSkill } = renderInput({ canClean: false, skills: [{ ...skills[0], releases: [], tags: {}, draft: { displayName: "未完成草稿", revision: 1, updatedAt: "", manifest: skills[0].releases[0].manifest } }] });
    await user.type(screen.getByRole("textbox", { name: "向 Agent Bot 提问" }), "/skill");
    expect(screen.queryByRole("option")).toBeNull();
    await user.keyboard("{Enter}");
    expect(onAddSkill).not.toHaveBeenCalled();
  });

  it("运行中技能只读，仍保留文件附件与普通输入", async () => {
    const attach = vi.fn(), onAddSkill = vi.fn();
    function FrozenInput() {
      const [nonce, setNonce] = useState(0);
      return <><button onClick={() => setNonce(value => value + 1)}>打开目录</button><ChatPromptInput value="" onChange={vi.fn()} onSubmit={vi.fn()} skills={skills} skillsDisabled loading={false} failed={false} skillReferences={[]} onAddSkill={onAddSkill} ariaLabel="向 Agent Bot 提问" canClean={false} openSkillPicker={nonce} catalogFooter={<button onClick={attach}>附加测试文件</button>} /></>;
    }
    render(<FrozenInput />);
    await userEvent.setup().click(screen.getByRole("button", { name: "打开目录" }));
    const option = await screen.findByRole("option", { name: /部署审查/ });
    expect(option.getAttribute("aria-disabled")).toBe("true");
    await userEvent.setup().click(screen.getByRole("button", { name: "附加测试文件" }));
    expect(attach).toHaveBeenCalledOnce();
    expect(onAddSkill).not.toHaveBeenCalled();
    expect(screen.getByLabelText("向 Agent Bot 提问")).toHaveProperty("disabled", false);
  });
  it.each([false, true])("富文本=%s 时保留输入框 ID，输入法确认键不提交", async rich => {
    const user = userEvent.setup();
    const { onSubmit } = renderInput({ id: "main-message", value: "正文", inlineReferences: rich ? [] : undefined, canClean: false });
    const input = await screen.findByRole("textbox", { name: "向 Agent Bot 提问" });
    expect(input.id).toBe("main-message");
    await user.click(input);
    fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
    expect(onSubmit).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: "Enter", keyCode: 13 });
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });
  it("统一 slash 列表展示 Skill/MCP 与三种可见性，/mcp 仅搜索 MCP", async () => {
    const user = userEvent.setup(); const select = vi.fn(() => true);
    renderInput({ capabilityCandidates: [{ kind: "mcp", id: "mcp:docs", label: "文档检索", description: "检索团队资料", scope: "公开", searchText: "MCP docs 文档检索", onSelect: select }], canClean: false });
    const input = screen.getByLabelText("向 Agent Bot 提问");
    await user.type(input, "/");
    expect(screen.getByRole("option", { name: /部署审查.*Skill.*工作区/ }).classList.contains("bg-surface-selected")).toBe(true);
    expect(screen.getByRole("option", { name: /文档检索.*MCP.*公开/ }).classList.contains("bg-surface-selected")).toBe(false);
    await user.keyboard("mcp 文档");
    expect(screen.getByRole("option", { name: /文档检索.*MCP.*公开/ }).classList.contains("bg-surface-selected")).toBe(true);
    await user.keyboard("{Enter}");
    expect(select).toHaveBeenCalledTimes(1);
    expect((input as HTMLTextAreaElement).value).toBe("");
    expect(document.activeElement).toBe(input);
  });

  it("MCP 预检失败保留 slash，等待期间连续选择不重复调用，编辑草稿不被晚响应覆盖", async () => {
    const user = userEvent.setup();
    let finish!: (ready: boolean) => void;
    const select = vi.fn(() => new Promise<boolean>(resolve => { finish = resolve; }));
    const { onSubmit } = renderInput({ capabilityCandidates: [{ kind: "mcp", id: "mcp:docs", label: "文档检索", description: "检索", scope: "个人", searchText: "MCP docs", onSelect: select }], canClean: false });
    const input = screen.getByLabelText("向 Agent Bot 提问") as HTMLTextAreaElement;
    await user.type(input, "/mcp");
    await user.keyboard("{Enter}{Enter}");
    expect(select).toHaveBeenCalledTimes(1);
    finish(false);
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(input.value).toBe("/mcp");
    await user.keyboard("{Enter}");
    await user.keyboard(" docs");
    finish(true);
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(input.value).toBe("/mcp docs");
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("工作区 Skill 显示工作区标记，已选能力显示选中状态", async () => {
    const user = userEvent.setup();
    renderInput({ skills: [{ ...skills[0], scope: "workspace_private" }], skillReferences: [{ capabilityId: skills[0].id, releaseVersion: "2.0.0" }] });
    await user.type(screen.getByLabelText("向 Agent Bot 提问"), "/部");
    const option = screen.getByRole("option", { name: /部署审查.*工作区/ });
    expect(option.querySelector(".lucide-check")).toBeTruthy();
  });

  it("@ 候选按职责区分同名身份，键盘选择只更新草稿并回焦", async () => {
    const user = userEvent.setup();
    const onSelectMention = vi.fn();
    renderInput({ agents, onSelectMention });
    const input = screen.getByLabelText("向 Agent Bot 提问") as HTMLTextAreaElement;
    await user.type(input, "请 @小林");

    expect(screen.getByRole("dialog", { name: "Agent 候选" })).toBeTruthy();
    expect(screen.getByRole("listbox", { name: "Agent 候选" })).toBeTruthy();
    expect(screen.getAllByRole("option", { name: /小林/ })).toHaveLength(2);
    const first = screen.getByRole("option", { name: /代码审查.*公开/ });
    const second = screen.getByRole("option", { name: /安全审查.*Workspace/ });
    expect(first.classList.contains("bg-surface-selected")).toBe(true);
    expect(second.classList.contains("bg-surface-selected")).toBe(false);
    await user.keyboard("{ArrowDown}");
    expect(first.classList.contains("bg-surface-selected")).toBe(false);
    expect(second.classList.contains("bg-surface-selected")).toBe(true);
    expect(input.getAttribute("aria-activedescendant")).toBe(second.id);
    await user.keyboard("{Enter}");

    expect(onSelectMention).toHaveBeenCalledWith(expect.objectContaining({
      agentAssetId: "agent-review-workspace",
      releaseVersion: "2.0.0",
    }));
    expect((input as HTMLTextAreaElement).value).toBe("请 @小林 ");
    expect(document.activeElement).toBe(input);
  });

  it("富文本点名在原位内联显示，续写、删除和撤销同步目标身份", async () => {
    const user = userEvent.setup();
    const selected = vi.fn(), removed = vi.fn(), submitted = vi.fn();
    function Fixture() {
      const [value, setValue] = useState("");
      const [mention, setMention] = useState<React.ComponentProps<typeof ChatPromptInput>["mention"]>();
      return <ChatPromptInput value={value} onChange={setValue} onSubmit={() => submitted(value, mention)} skills={[]} loading={false} failed={false} skillReferences={[]} onAddSkill={vi.fn()} ariaLabel="点名正文" canClean={false} inlineReferences={[]} agents={agents} mention={mention} onSelectMention={next => { selected(next); setMention(next); }} onRemoveMention={() => { removed(); setMention(undefined); }} />;
    }
    render(<Fixture />);
    const input = await screen.findByRole("textbox", { name: "点名正文" });
    await user.click(input);
    await user.keyboard("请处理 @小林{ArrowDown}{Enter}");
    const mention = await screen.findByText("@小林", { selector: '[data-slot="prompt-mention"]' });
    expect(input.contains(mention)).toBe(true);
    expect(mention.className).toContain("text-info");
    expect(mention.getAttribute("contenteditable")).toBe("false");
    expect(submitted).not.toHaveBeenCalled();
    await act(async () => { await new Promise<void>(resolve => requestAnimationFrame(() => resolve())); });
    await user.keyboard("核对变更{Enter}");
    expect(submitted).toHaveBeenLastCalledWith("请处理 @小林 核对变更", expect.objectContaining({ agentAssetId: agents[1].agentAssetId }));
    const leaves = input.querySelectorAll("[data-slate-string], [data-slate-zero-width]");
    const first = leaves[0].firstChild!, last = leaves[leaves.length - 1].firstChild!;
    const range = document.createRange(); range.setStart(first, 0); range.setEnd(last, last.textContent?.length ?? 0);
    const selection = window.getSelection()!; selection.removeAllRanges(); selection.addRange(range);
    fireEvent.pointerUp(input);
    await user.keyboard("{Backspace}");
    await waitFor(() => expect(removed).toHaveBeenCalledOnce());
    expect(input.querySelector('[data-slot="prompt-mention"]')).toBeNull();
    await act(async () => { fireEvent(input, new InputEvent("beforeinput", { inputType: "historyUndo", bubbles: true, cancelable: true })); });
    await waitFor(() => expect(input.querySelector('[data-slot="prompt-mention"]')).toBeTruthy());
    expect(selected).toHaveBeenLastCalledWith(expect.objectContaining({ agentAssetId: agents[1].agentAssetId }));
  });

  it("同身份的新成员对象不会在发送清空后插入空点名并妨碍失败恢复", async () => {
    const original = "@小林 完整工作说明";
    function Fixture() {
      const [value, setValue] = useState(original);
      return <><button onClick={() => setValue("")}>模拟发送</button><button onClick={() => setValue(original)}>恢复失败草稿</button><ChatPromptInput value={value} onChange={setValue} onSubmit={() => setValue("")} skills={[]} loading={false} failed={false} skillReferences={[]} onAddSkill={vi.fn()} ariaLabel="失败草稿" canClean={false} inlineReferences={[]} mention={{ ...agents[1] }} /></>;
    }
    render(<Fixture />);
    const input = await screen.findByRole("textbox", { name: "失败草稿" });
    await userEvent.setup().click(screen.getByRole("button", { name: "模拟发送" }));
    await waitFor(() => expect(input.querySelector('[data-slot="prompt-mention"]')).toBeNull());
    expect(input.textContent?.replace(/\uFEFF/g, "")).toBe("");
    await userEvent.setup().click(screen.getByRole("button", { name: "恢复失败草稿" }));
    expect(input.textContent?.replace(/\uFEFF/g, "")).toBe(original);
  });

  it("受限 @ 候选保留原因，键盘只会选择可调用项", async () => {
    const user = userEvent.setup();
    const onSelectMention = vi.fn();
    renderInput({
      agents: [
        { ...agents[0], disabled: true, restriction: "RoleUse 尚未授权" },
        agents[1],
      ],
      onSelectMention,
    });
    const input = screen.getByLabelText("向 Agent Bot 提问");
    await user.type(input, "@小林");
    expect(screen.getByRole("option", { name: /RoleUse 尚未授权/ }).getAttribute("data-disabled")).toBe("true");
    await user.keyboard("{Enter}");
    expect(onSelectMention).toHaveBeenCalledWith(expect.objectContaining({ agentAssetId: "agent-review-workspace" }));
  });

  it("在正文空白后的 slash 查询按显示名称匹配，并保持 Textarea 焦点", async () => {
    const user = userEvent.setup();
    const { onChange } = renderInput();
    const input = screen.getByLabelText("向 Agent Bot 提问");
    await user.type(input, "请帮我 /部");

    expect(screen.getByRole("option", { name: /部署审查/ })).toBeTruthy();
    expect(input.className).toContain("bg-transparent");
    expect(input.className).not.toContain("border-[var(--border)]");
    await new Promise((resolve) => window.requestAnimationFrame(resolve));
    expect(document.activeElement).toBe(input);
    expect(
      document.querySelector('[data-slot="popover-content"]')?.className,
    ).toContain("w-[var(--radix-popper-anchor-width)]");
    expect(onChange).toHaveBeenLastCalledWith("请帮我 /部");
    expect(input.getAttribute("aria-activedescendant")).toBe(
      screen.getByRole("option", { name: /部署审查/ }).id,
    );
  });

  it("选择 Skill 仅删除当前 slash token，保留内部快照引用并回焦点", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onAddSkill = vi.fn();
    renderInput({
      value: "保留正文 /skill deploy 后续正文",
      onChange,
      onAddSkill,
    });
    const input = screen.getByLabelText(
      "向 Agent Bot 提问",
    ) as HTMLTextAreaElement;
    input.focus();
    input.setSelectionRange(
      "保留正文 /skill deploy".length,
      "保留正文 /skill deploy".length,
    );
    fireEvent.select(input);

    await user.click(screen.getByRole("option", { name: /部署审查/ }));
    expect(onChange).toHaveBeenCalledWith("保留正文  后续正文");
    expect(onAddSkill).toHaveBeenCalledWith({
      capabilityId: "skill-deploy",
      releaseVersion: "2.0.0",
    });
    await new Promise((resolve) => window.requestAnimationFrame(resolve));
    expect(document.activeElement).toBe(input);
    expect(input.selectionStart).toBe("保留正文 ".length);
  });

  it("外部 nonce 打开独立 Skill 搜索器，键盘选择不改草稿并回焦", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onAddSkill = vi.fn();
    const { rerender } = render(
      <ControlledPrompt
        value="保留中的草稿"
        onChange={onChange}
        onSubmit={vi.fn()}
        skills={skills}
        loading={false}
        failed={false}
        skillReferences={[]}
        onAddSkill={onAddSkill}
        ariaLabel="向 Agent Bot 提问"
        canClean
        openSkillPicker={0}
      />,
    );
    const input = screen.getByLabelText("向 Agent Bot 提问");
    rerender(
      <ControlledPrompt
        value="保留中的草稿"
        onChange={onChange}
        onSubmit={vi.fn()}
        skills={skills}
        loading={false}
        failed={false}
        skillReferences={[]}
        onAddSkill={onAddSkill}
        ariaLabel="向 Agent Bot 提问"
        canClean
        openSkillPicker={1}
      />,
    );

    const search = await screen.findByRole("textbox", {
      name: "搜索 Skill",
    });
    expect(screen.getByRole("dialog", { name: "使用 Skill" })).toBeTruthy();
    expect(screen.getByRole("option", { name: /部署审查/ }).classList.contains("bg-surface-selected")).toBe(true);
    await user.type(search, "部署");
    await user.keyboard("{ArrowDown}{Enter}");

    expect(onAddSkill).toHaveBeenCalledWith({
      capabilityId: "skill-deploy",
      releaseVersion: "2.0.0",
    });
    expect(onChange).not.toHaveBeenCalled();
    expect((input as HTMLTextAreaElement).value).toBe("保留中的草稿");
    await new Promise((resolve) => window.requestAnimationFrame(resolve));
    expect(document.activeElement).toBe(input);
  });

  it("外部 Skill 搜索器在上限和关闭时保留草稿并回焦", async () => {
    const user = userEvent.setup();
    const references = Array.from({ length: 8 }, (_, index) => ({
      capabilityId: `existing-${index}`,
      releaseVersion: "1.0.0",
    }));
    const { rerender } = render(
      <ControlledPrompt
        value="不插入 slash"
        onChange={vi.fn()}
        onSubmit={vi.fn()}
        skills={skills}
        loading={false}
        failed={false}
        skillReferences={references}
        onAddSkill={vi.fn()}
        ariaLabel="向 Agent Bot 提问"
        canClean
        openSkillPicker={0}
      />,
    );
    const input = screen.getByLabelText("向 Agent Bot 提问");
    rerender(
      <ControlledPrompt
        value="不插入 slash"
        onChange={vi.fn()}
        onSubmit={vi.fn()}
        skills={skills}
        loading={false}
        failed={false}
        skillReferences={references}
        onAddSkill={vi.fn()}
        ariaLabel="向 Agent Bot 提问"
        canClean
        openSkillPicker={1}
      />,
    );

    const search = await screen.findByRole("textbox", {
      name: "搜索 Skill",
    });
    expect(
      screen
        .getByRole("option", { name: /部署审查/ })
        .getAttribute("data-disabled"),
    ).toBe("true");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "使用 Skill" })).toBeNull();
    await new Promise((resolve) => window.requestAnimationFrame(resolve));
    expect(document.activeElement).toBe(input);
    expect((input as HTMLTextAreaElement).value).toBe("不插入 slash");
  });

  it("/clean 只回填草稿，Enter 在非候选状态才提交", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onSubmit = vi.fn();
    renderInput({ value: "/c", onChange, onSubmit });
    const input = screen.getByLabelText(
      "向 Agent Bot 提问",
    ) as HTMLTextAreaElement;
    input.focus();
    input.setSelectionRange(2, 2);
    fireEvent.select(input);

    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledWith("/clean");
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(input, { target: { value: "明确发送" } });
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("IME 组合期间不打开候选、不选择也不提交", () => {
    const onChange = vi.fn();
    const onSubmit = vi.fn();
    renderInput({ onChange, onSubmit });
    const input = screen.getByLabelText("向 Agent Bot 提问");
    fireEvent.compositionStart(input);
    fireEvent.change(input, { target: { value: "/" } });
    fireEvent.keyDown(input, { key: "Enter", isComposing: true });

    expect(screen.queryByRole("option")).toBeNull();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("Escape 关闭候选，Skill 引用达到八个时不接受新的 Skill", async () => {
    const user = userEvent.setup();
    const onAddSkill = vi.fn();
    const references = Array.from({ length: 8 }, (_, index) => ({
      capabilityId: `existing-${index}`,
      releaseVersion: "1.0.0",
    }));
    renderInput({ value: "/部", skillReferences: references, onAddSkill });
    const input = screen.getByLabelText(
      "向 Agent Bot 提问",
    ) as HTMLTextAreaElement;
    input.focus();
    input.setSelectionRange(2, 2);
    fireEvent.select(input);
    expect(
      screen
        .getByRole("option", { name: /部署审查/ })
        .getAttribute("data-disabled"),
    ).toBe("true");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("option")).toBeNull();
    expect(document.activeElement).toBe(input);
    expect(onAddSkill).not.toHaveBeenCalled();
  });

  it("光标未移动的 selection 事件不会重置方向键高亮", async () => {
    const user = userEvent.setup();
    const onAddSkill = vi.fn();
    const spreadsheetSkill: Capability = {
      ...skills[0],
      id: "skill-spreadsheets",
      name: "spreadsheets",
      displayName: "Spreadsheets",
    };
    const securitySkill: Capability = {
      ...skills[0],
      id: "skill-security",
      name: "security-scan",
      displayName: "Security Scan",
      releases: [
        {
          ...skills[0].releases[0],
          version: "3.0.0",
          manifest: {
            ...skills[0].releases[0].manifest,
            name: "security-scan",
            version: "3.0.0",
            raw: "description: Scan repositories for security issues",
          },
        },
      ],
      tags: { latest: "3.0.0" },
    };
    renderInput({
      value: "/S",
      skills: [spreadsheetSkill, securitySkill],
      canClean: false,
      onAddSkill,
    });
    const input = screen.getByLabelText(
      "向 Agent Bot 提问",
    ) as HTMLTextAreaElement;
    input.focus();
    input.setSelectionRange(2, 2);
    fireEvent.select(input);
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.select(input);
    await user.keyboard("{Enter}");

    expect(onAddSkill).toHaveBeenCalledWith({
      capabilityId: "skill-security",
      releaseVersion: "3.0.0",
    });
  });

  it("加载、读取失败和空匹配状态保持浮层打开，Enter 不发送 slash 草稿", async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    const loading = renderInput({ value: "/unknown", loading: true, onSubmit });
    const input = screen.getByLabelText(
      "向 Agent Bot 提问",
    ) as HTMLTextAreaElement;
    input.focus();
    input.setSelectionRange(8, 8);
    fireEvent.select(input);
    expect(screen.getByRole("status")).toHaveProperty(
      "textContent",
      "正在读取可用 Skill…",
    );
    await user.keyboard("{Enter}");
    expect(onSubmit).not.toHaveBeenCalled();
    expect(input.getAttribute("aria-activedescendant")).toBeNull();
    loading.unmount();

    renderInput({ value: "/unknown", failed: true });
    const failedInput = screen.getByLabelText(
      "向 Agent Bot 提问",
    ) as HTMLTextAreaElement;
    failedInput.focus();
    failedInput.setSelectionRange(8, 8);
    fireEvent.select(failedInput);
    expect(screen.getByRole("status")).toHaveProperty(
      "textContent",
      "Skill 目录读取失败，请重试。",
    );
  });

  it("Skill 加载时外部能力目录切换到连接 MCP 自动聚焦，直接键入即可搜索 MCP", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const props: React.ComponentProps<typeof ChatPromptInput> = {
      value: "保留草稿", onChange, onSubmit: vi.fn(), skills: [], loading: true,
      failed: false, skillReferences: [], onAddSkill: vi.fn(), ariaLabel: "向 Agent Bot 提问",
      canClean: false, onCatalogOpenChange: vi.fn(), openSkillPicker: 0,
      capabilityCandidates: [{ kind: "mcp", id: "mcp:release", label: "发布检查", description: "v2.1.0", scope: "工作区", searchText: "MCP release 发布检查", onSelect: () => true }],
    };
    const { rerender } = render(<ControlledPrompt {...props} />);
    rerender(<ControlledPrompt {...props} openSkillPicker={1} />);
    await user.click(await screen.findByRole("button", { name: /连接 MCP/ }));
    const search = await screen.findByRole("textbox", { name: "搜索 MCP" });
    await new Promise(resolve => requestAnimationFrame(resolve));
    expect(document.activeElement).toBe(search);
    expect(search).toHaveProperty("disabled", false);
    await user.keyboard("release");
    expect(search).toHaveProperty("value", "release");
    expect(screen.getByRole("option", { name: /发布检查/ })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "向 Agent Bot 提问" })).toHaveProperty("value", "保留草稿");
    expect(onChange).not.toHaveBeenCalled();
  });

  it("Skill 读取失败不阻断外部目录二级菜单的 MCP 键盘选择", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn(() => true);
    const onChange = vi.fn();
    const onSubmit = vi.fn();
    const props: React.ComponentProps<typeof ChatPromptInput> = {
      value: "保留草稿", onChange, onSubmit, skills: [], loading: false,
      failed: true, skillReferences: [], onAddSkill: vi.fn(), ariaLabel: "向 Agent Bot 提问",
      canClean: false, onCatalogOpenChange: vi.fn(), openSkillPicker: 0,
      capabilityCandidates: [{ kind: "mcp", id: "mcp:release", label: "发布检查", description: "v2.1.0", scope: "工作区", searchText: "MCP release 发布检查", onSelect }],
    };
    const { rerender } = render(<ControlledPrompt {...props} />);
    rerender(<ControlledPrompt {...props} openSkillPicker={1} />);
    await user.click(await screen.findByRole("button", { name: /连接 MCP/ }));
    await screen.findByRole("option", { name: /发布检查/ });
    await new Promise(resolve => requestAnimationFrame(resolve));
    await user.keyboard("release{Enter}");
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onChange).not.toHaveBeenCalled();
    expect(onSubmit).not.toHaveBeenCalled();
    await new Promise(resolve => requestAnimationFrame(resolve));
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "向 Agent Bot 提问" }));
    expect(screen.queryByRole("dialog", { name: "添加能力和资料" })).toBeNull();
  });

  it("方案 B 悬停与方向键联动二级面板，/ 补全按 Skill 与 MCP 分组并着色区分", async () => {
    const user = userEvent.setup();
    const props: React.ComponentProps<typeof ChatPromptInput> = {
      value: "", onChange: vi.fn(), onSubmit: vi.fn(), skills, loading: false,
      failed: false, skillReferences: [], onAddSkill: vi.fn(), ariaLabel: "向 Agent Bot 提问",
      canClean: false, onCatalogOpenChange: vi.fn(), openSkillPicker: 0,
      capabilityCandidates: [
        { kind: "mcp", id: "mcp:docs", label: "文档检索", description: "检索团队资料", scope: "公开", searchText: "MCP docs 文档检索", onSelect: () => true },
        { kind: "agent", id: "agent:helper", label: "平台助手", description: "协助编排", scope: "内置", searchText: "Agent helper 平台助手", onSelect: () => true },
      ],
    };
    const { rerender } = render(<ControlledPrompt {...props} />);
    rerender(<ControlledPrompt {...props} openSkillPicker={1} />);
    const skillTrigger = await screen.findByRole("button", { name: /引用 Skill/ });
    const mcpTrigger = screen.getByRole("button", { name: /连接 MCP/ });
    await user.hover(skillTrigger);
    expect(await screen.findByRole("textbox", { name: "搜索 Skill" })).toBeTruthy();
    expect(screen.getByRole("option", { name: /部署审查/ })).toBeTruthy();
    await user.hover(mcpTrigger);
    expect(await screen.findByRole("textbox", { name: "搜索 MCP" })).toBeTruthy();
    expect(screen.getByRole("option", { name: /文档检索/ })).toBeTruthy();
    await user.click(mcpTrigger);
    await new Promise(resolve => requestAnimationFrame(resolve));
    await user.keyboard("{ArrowLeft}");
    expect(document.activeElement).toBe(mcpTrigger);
    await user.keyboard("{Escape}");

    const input = screen.getByRole("textbox", { name: "向 Agent Bot 提问" });
    await user.type(input, "/");
    const skillOption = await screen.findByRole("option", { name: /部署审查/ });
    const mcpOption = screen.getByRole("option", { name: /文档检索/ });
    expect(skillOption.innerHTML).toContain("bg-warning-soft");
    expect(mcpOption.innerHTML).toContain("bg-success-soft");
    expect(screen.getAllByRole("presentation").map(el => el.textContent)).toEqual(expect.arrayContaining([expect.stringContaining("Skill"), expect.stringContaining("MCP")]));
  });

  it("Skill 读取失败不阻断 slash MCP 的键盘选择和 token 消费", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn(() => true);
    const onSubmit = vi.fn();
    renderInput({
      value: "保留正文 /mcp release", failed: true, onSubmit,
      capabilityCandidates: [{ kind: "mcp", id: "mcp:release", label: "发布检查", description: "v2.1.0", scope: "工作区", searchText: "MCP release 发布检查", onSelect }],
    });
    const input = screen.getByRole("textbox", { name: "向 Agent Bot 提问" }) as HTMLTextAreaElement;
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
    fireEvent.select(input);
    expect(screen.getByRole("option", { name: /发布检查/ })).toBeTruthy();
    await user.keyboard("{Enter}");
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(input.value).toBe("保留正文 ");
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("点击能力目录外的可聚焦按钮关闭面板，保留该按钮焦点", async () => {
    const user = userEvent.setup();
    const props: React.ComponentProps<typeof ChatPromptInput> = {
      value: "保留草稿", onChange: vi.fn(), onSubmit: vi.fn(), skills, loading: false,
      failed: false, skillReferences: [], onAddSkill: vi.fn(), ariaLabel: "向 Agent Bot 提问",
      canClean: false, onCatalogOpenChange: vi.fn(), openSkillPicker: 0,
    };
    const view = (nonce: number) => <><ControlledPrompt {...props} openSkillPicker={nonce} /><button type="button">外部操作</button></>;
    const { rerender } = render(view(0));
    rerender(view(1));
    await screen.findByRole("dialog", { name: "添加能力和资料" });
    await new Promise(resolve => requestAnimationFrame(resolve));
    const outside = screen.getByRole("button", { name: "外部操作" });
    await user.click(outside);
    await new Promise(resolve => requestAnimationFrame(resolve));
    expect(screen.queryByRole("dialog", { name: "添加能力和资料" })).toBeNull();
    expect(document.activeElement).toBe(outside);
    expect(screen.getByRole("textbox", { name: "向 Agent Bot 提问" })).toHaveProperty("value", "保留草稿");
  });
  it("目录加载时不会用 Enter 选择未显示的 clean 命令", async () => {
    const user = userEvent.setup();
    const { onChange, onSubmit } = renderInput({ value: "/", loading: true });
    const input = screen.getByLabelText("向 Agent Bot 提问") as HTMLTextAreaElement;
    input.focus(); input.setSelectionRange(1, 1); fireEvent.select(input);
    expect(screen.getByRole("status")).toBeTruthy();
    expect(screen.queryByRole("option")).toBeNull();
    await user.keyboard("{Enter}");
    expect(onChange).not.toHaveBeenCalled();
    expect(onSubmit).not.toHaveBeenCalled();
  });

});

describe("输入预测", () => {
  it.each([false, true])("富文本=%s：Tab 接受但不发送，保留焦点", async rich => {
    const dismissed = vi.fn();
    const { onChange, onSubmit } = renderInput({ prediction: "继续说明", onDismissPrediction: dismissed, ...(rich ? { inlineReferences: [] } : {}) });
    const input = await screen.findByRole("textbox", { name: "向 Agent Bot 提问" }); input.focus();
    expect(document.getElementById(input.getAttribute("aria-describedby")!)?.textContent).toContain("继续说明");
    fireEvent.keyDown(input, { key: "Tab" });
    expect(onChange).toHaveBeenCalledWith("继续说明"); expect(dismissed).toHaveBeenCalled(); expect(onSubmit).not.toHaveBeenCalled();
    await act(async () => { await new Promise(resolve => requestAnimationFrame(resolve)); }); expect(document.activeElement).toBe(input);
  });
  it.each([false, true])("富文本=%s：Esc、输入法和修改键不接受预测", async rich => {
    const dismissed = vi.fn(); const { onChange, onSubmit } = renderInput({ prediction: "继续", onDismissPrediction: dismissed, ...(rich ? { inlineReferences: [] } : {}) });
    const input = await screen.findByRole("textbox", { name: "向 Agent Bot 提问" });
    act(() => input.focus());
    fireEvent.keyDown(input, { key: "Escape" }); expect(dismissed).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(input, { key: "Tab", shiftKey: true }); fireEvent.keyDown(input, { key: "Tab", keyCode: 229 }); expect(onChange).not.toHaveBeenCalled();
    fireEvent.compositionStart(input); expect(dismissed).toHaveBeenCalledTimes(2);
    fireEvent.keyDown(input, { key: "Enter", keyCode: 229 }); expect(onSubmit).not.toHaveBeenCalled();
  });
  it("Enter 不接受预测，手动输入清除预测", () => {
    const dismissed = vi.fn(); const { onChange, onSubmit } = renderInput({ prediction: "继续", onDismissPrediction: dismissed });
    const input = screen.getByRole("textbox", { name: "向 Agent Bot 提问" });
    fireEvent.keyDown(input, { key: "Enter" }); expect(onSubmit).toHaveBeenCalledOnce(); expect(onChange).not.toHaveBeenCalled();
    fireEvent.change(input, { target: { value: "手动" } }); expect(dismissed).toHaveBeenCalled(); expect(onChange).toHaveBeenCalledWith("手动");
  });
});

it("禁用或候选输入时不显示或接受预测", () => {
  const { onChange } = renderInput({ prediction: "继续", disabled: true });
  let input = screen.getByRole("textbox", { name: "向 Agent Bot 提问" });
  expect(input.getAttribute("aria-describedby")).toBeNull(); fireEvent.keyDown(input, { key: "Tab" }); expect(onChange).not.toHaveBeenCalled();
  cleanup();
  renderInput({ prediction: "继续", value: "/" });
  input = screen.getByRole("textbox", { name: "向 Agent Bot 提问" });
  expect(input.getAttribute("aria-describedby")).toBeNull();
});

it("支持粘贴截图与拖拽文件触发上传回调", () => {
  const onUploadFiles = vi.fn();
  renderInput({ onUploadFiles });
  const input = screen.getByRole("textbox", { name: "向 Agent Bot 提问" });
  const pasted = new File(["img"], "image.png", { type: "image/png" });
  fireEvent.paste(input, { clipboardData: { files: [pasted], items: [], getData: () => "" } });
  expect(onUploadFiles).toHaveBeenCalledTimes(1);
  expect(onUploadFiles.mock.calls[0][0][0].name).toMatch(/^pasted-image-\d+-1\.png$/);

  const dropzone = input.closest('[data-slot="prompt-dropzone"]')!;
  const dropped = new File(["hello"], "notes.md", { type: "text/markdown" });
  fireEvent.dragOver(dropzone, { dataTransfer: { types: ["Files"] } });
  expect(screen.getByRole("status").textContent).toContain("松开鼠标");
  fireEvent.drop(dropzone, { dataTransfer: { types: ["Files"], files: [dropped] } });
  expect(onUploadFiles).toHaveBeenCalledTimes(2);
  expect(onUploadFiles.mock.calls[1][0]).toEqual([dropped]);
});
