// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { StageSnapshot, TaskContext, TaskSnapshot } from "../lib/types";
import {
  getTaskObservabilityOverview,
  getTaskObservabilityTrace,
  listStageFiles,
} from "../lib/http-api";
import { StageInspector, StageOverview } from "./worknode-inspector";

vi.mock("../lib/http-api", () => ({
  getTaskObservabilityOverview: vi.fn(),
  getTaskObservabilityTrace: vi.fn(),
  listStageFiles: vi.fn(),
  readStageFile: vi.fn(),
}));
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.resetAllMocks();
});

const taskContext: TaskContext = {
  objective: "修复时间敏感测试",
  revision: 3,
  frozenAt: "2026-08-10T09:00:00Z",
  flowInputs: {},
  documents: [],
  workItems: [],
};

const completedStage: StageSnapshot = {
  id: "deliver",
  title: "整理交付",
  status: "completed",
  dependsOn: ["review"],
  inputs: ["review.md"],
  outputs: ["delivery.md"],
  codeRevision: "a7458af09b4dfffe2d79fde0ca832b1faf2bff50",
  artifacts: [
    {
      name: "delivery.md",
      path: "outputs/delivery.md",
      size: 128,
      sha256: "a".repeat(64),
    },
  ],
  result:
    "# WorkNode Summary\n\n## 结果 / Outcome\n\nPrepared the verified delivery summary.\n\n## 文件 / Files\n\n- `outputs/delivery.md` — verified delivery notes\n\n## 验证 / Verification\n\n- Unit checks passed.\n\n## 风险与后续 / Risks and follow-ups\n\n- 无 / None",
  agent: {
    model: {
      providerId: "openai",
      modelId: "gpt-5.3-codex",
      profile: "coding",
      protocol: "openai-responses",
    },
    runtime: {
      driver: "acp",
      id: "codex",
      displayName: "Codex CLI",
      version: "0.147.0",
      adapter: "@agentclientprotocol/codex-acp",
      adapterVersion: "1.2.0",
      protocolVersion: 1,
    },
    prompt: "Execute the declared WorkNode inputs and produce every required output.",
    subagents: [
      {
        name: "contract-checker",
        description: "检查交付文件与状态合同",
        prompt: "Review the delivery contract without modifying the workspace.",
        modelInheritFrom: "parent",
      },
    ],
    skills: [{ name: "mr-delivery", version: "2.4.0" }],
    mcp: [{ name: "gitlab", version: "3.2.0" }],
  },
};

const mergeRequest: NonNullable<TaskSnapshot["mergeRequest"]> = {
  provider: "github",
  branch: "fusion/task-b71841826afc7c2c",
  url: "https://github.com/lattice-hub/pole-python/pull/10",
  number: 10,
};

function renderOverview(
  stage: StageSnapshot = completedStage,
  publication: TaskSnapshot["mergeRequest"] = mergeRequest,
) {
  const onOpenCode = vi.fn();
  const onOpenArtifacts = vi.fn();
  render(
    <StageOverview
      stage={stage}
      taskContext={taskContext}
      mergeRequest={publication}
      onOpenTaskContext={vi.fn()}
      onOpenCode={onOpenCode}
      onOpenArtifacts={onOpenArtifacts}
    />,
  );
  return { onOpenCode, onOpenArtifacts };
}

function renderTrace() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <StageInspector
          workspaceId="platform-engineering"
          taskId="task-deliver"
          worknodes={[completedStage]}
          stage={completedStage}
          selectedWorkNodeId="deliver"
          taskStatus="completed"
          taskContext={taskContext}
          mode="stage"
          view="Trace"
          connected={false}
          onChangeView={vi.fn()}
          onSelectStage={vi.fn()}
          onOpenTopology={vi.fn()}
          onBackToOverview={vi.fn()}
          onOpenTaskContext={vi.fn()}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function renderExecutionOverview(
  worknodes: StageSnapshot[] = [completedStage],
  selectedWorkNodeId: string | null = null,
) {
  if (!vi.mocked(getTaskObservabilityTrace).getMockImplementation())
    vi.mocked(getTaskObservabilityTrace).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "trace-empty",
      availability: "partial",
      spans: [],
      warnings: [],
    });
  if (!vi.mocked(listStageFiles).getMockImplementation())
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: completedStage.id,
      scope: "code",
      revision: completedStage.codeRevision ?? "unknown",
      files: [],
    });
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const onSelectStage = vi.fn();
  const onResume = vi.fn();
  const onOpenReview = vi.fn();
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <StageInspector
          workspaceId="platform-engineering"
          taskId="task-deliver"
          worknodes={worknodes}
          selectedWorkNodeId={selectedWorkNodeId}
          taskStatus="completed"
          taskContext={taskContext}
          connected={false}
          onResume={onResume}
          onSelectStage={onSelectStage}
          onOpenReview={onOpenReview}
          onOpenTaskContext={vi.fn()}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { onSelectStage, onResume, onOpenReview };
}

const lightOnlyThemeClass =
  /(?:^|\s)(?:bg-white|bg-neutral-\d+|text-neutral-\d+|border-black\/\d+|divide-black\/\d+|bg-black\/\d+)(?:\s|$)/;

function expectSemanticThemeClasses(container: HTMLElement) {
  const offenders = [
    container,
    ...Array.from(container.querySelectorAll<HTMLElement>("[class]")),
  ]
    .filter((element) => lightOnlyThemeClass.test(element.className))
    .map((element) => element.className);
  expect(offenders).toEqual([]);
}

describe("StageOverview", () => {
  it("presents only real stage facts and evidence shortcuts", () => {
    const { onOpenCode, onOpenArtifacts } = renderOverview();

    expect(
      screen.getByText("已生成 1 个声明产物，并冻结当前代码状态。"),
    ).toBeTruthy();
    expect(screen.getByText("a7458af09b")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "本 WorkNode 产物" })).toBeTruthy();
    expect(
      screen.getByRole("button", {
        name: /delivery\.mdoutputs\/delivery\.md128 B/,
      }),
    ).toBeTruthy();
    expect(screen.getByTitle("outputs/delivery.md")).toBeTruthy();
    expect(screen.getByText("128 B")).toBeTruthy();
    expect(screen.queryByText("09:42:18")).toBeNull();
    expect(screen.queryByText("00:00:06")).toBeNull();
    expect(screen.queryByText("0 / 3")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /上下文与核验证据/ }));
    fireEvent.click(screen.getAllByRole("button", { name: /代码快照/ }).find((button) => !button.hasAttribute("aria-expanded"))!);
    fireEvent.click(screen.getByRole("button", { name: /delivery.md/ }));
    expect(onOpenCode).toHaveBeenCalledOnce();
    expect(onOpenArtifacts).toHaveBeenCalledOnce();
  });

  it("renders the complete formatted WorkNode summary by default", async () => {
    renderOverview();

    expect(screen.getByRole("heading", { name: "完成总结" })).toBeTruthy();
    expect(
      await screen.findByText(
        "Prepared the verified delivery summary.",
        {},
        { timeout: 3_000 },
      ),
    ).toBeTruthy();
    expect(screen.getAllByText("outputs/delivery.md")).toHaveLength(2);
    expect(screen.getByText("Unit checks passed.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /result\.md/ })).toBeNull();
  });

  it("shows the controlled publication as part of the final WorkNode result", async () => {
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-b71841826afc7c2c"
        worknodes={[completedStage]}
        stage={completedStage}
        selectedWorkNodeId="deliver"
        taskStatus="completed"
        taskContext={taskContext}
        mergeRequest={mergeRequest}
        mode="stage"
        view="Overview"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    expect(await screen.findByText("WorkNode 受控发布结果")).toBeTruthy();
    expect(screen.getByText(mergeRequest.url)).toBeTruthy();
    const link = screen.getByRole("link", { name: "打开 PR #10" });
    expect(link.getAttribute("href")).toBe(mergeRequest.url);
    expect(link.getAttribute("target")).toBe("_blank");
  });

  it("keeps the WorkNode publication result visible when the legacy summary text is absent", async () => {
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-b71841826afc7c2c"
        worknodes={[{ ...completedStage, result: "" }]}
        stage={{ ...completedStage, result: "" }}
        selectedWorkNodeId="deliver"
        taskStatus="completed"
        taskContext={taskContext}
        mergeRequest={mergeRequest}
        mode="stage"
        view="Overview"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    expect(await screen.findByText("WorkNode 受控发布结果")).toBeTruthy();
    expect(screen.getByText(mergeRequest.url)).toBeTruthy();
  });

  it("does not attach the Task publication result to a non-final WorkNode", () => {
    const scope = {
      ...completedStage,
      id: "scope",
      title: "理解需求",
      dependsOn: [],
    };
    const delivery = { ...completedStage, dependsOn: ["scope"] };
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-b71841826afc7c2c"
        worknodes={[scope, delivery]}
        stage={scope}
        selectedWorkNodeId="scope"
        taskStatus="completed"
        taskContext={taskContext}
        mergeRequest={mergeRequest}
        mode="stage"
        view="Overview"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    expect(screen.queryByText("WorkNode 受控发布结果")).toBeNull();
    expect(screen.queryByText(mergeRequest.url)).toBeNull();
  });

  it("keeps execution contract and evidence behind progressive disclosure", () => {
    renderOverview();

    const contract = screen.getByText("输入与输出契约").closest('[data-slot="disclosure"]');
    const evidence = screen.getByText("上下文与核验证据").closest('[data-slot="disclosure"]');
    expect(contract?.getAttribute("data-state")).toBe("closed");
    expect(evidence?.getAttribute("data-state")).toBe("closed");

    fireEvent.click(screen.getByRole("button", { name: /输入与输出契约/ }));
    expect(contract?.getAttribute("data-state")).toBe("open");
  });

  it("makes failure the primary conclusion", () => {
    renderOverview({
      ...completedStage,
      status: "failed",
      failure: "unit gate failed",
      artifacts: [],
      codeRevision: undefined,
    });
    expect(
      screen.getByText("当前 WorkNode 未通过，请先查看失败原因。"),
    ).toBeTruthy();
    expect(screen.getByText("unit gate failed")).toBeTruthy();
  });

  it("keeps resume outside the WorkNode detail and explains an empty artifact result", () => {
    renderOverview({ ...completedStage, artifacts: [] });
    expect(screen.queryByRole("button", { name: /从此重跑/ })).toBeNull();
    expect(screen.getByText("当前 Attempt 没有冻结 Artifact。")).toBeTruthy();
  });
});

describe("StageInspector information architecture", () => {
  it("presents canonical ID-sorted worknodes in dependency order", () => {
    renderExecutionOverview([
      {
        ...completedStage,
        id: "backend-e2e",
        title: "后台 E2E 验收",
        status: "pending",
        dependsOn: ["implement", "review", "scope"],
      },
      {
        ...completedStage,
        id: "delivery",
        title: "整理交付",
        status: "pending",
        dependsOn: ["backend-e2e", "implement", "review", "scope"],
      },
      {
        ...completedStage,
        id: "implement",
        title: "TDD 实现",
        status: "pending",
        dependsOn: ["scope"],
      },
      {
        ...completedStage,
        id: "review",
        title: "独立审查",
        status: "pending",
        dependsOn: ["implement", "scope"],
      },
      {
        ...completedStage,
        id: "scope",
        title: "理解后台需求",
        status: "running",
        dependsOn: [],
      },
    ]);

    expect(
      screen
        .getAllByRole("button", { name: /检查 .* Node$/ })
        .map((button) => button.getAttribute("aria-label")),
    ).toEqual([
      "检查 理解后台需求 Node",
      "检查 TDD 实现 Node",
      "检查 独立审查 Node",
      "检查 后台 E2E 验收 Node",
      "检查 整理交付 Node",
    ]);
  });

  it("shows execution timing and exposes real retry and rollback intents as queue actions", async () => {
    vi.mocked(getTaskObservabilityTrace).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "trace-1",
      availability: "available",
      warnings: [],
      spans: [
        {
          id: "stage-2",
          name: "stage.attempt",
          status: "ok",
          workNodeId: "deliver",
          attempt: 2,
          startedAt: "2026-08-13T01:02:03Z",
          endedAt: "2026-08-13T01:03:07.400Z",
          durationMs: 64_400,
          attributes: {},
          tokens: {
            input: 0,
            output: 0,
            reasoning: 0,
            cacheRead: 0,
            cacheWrite: 0,
          },
          cost: { available: false, source: "unknown" },
        },
      ],
    });
    const { onSelectStage, onResume } = renderExecutionOverview([
      { ...completedStage, attempt: 2 },
    ]);

    expect(await screen.findByText("1m 4s")).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: "文件" }));
    expect(
      screen.getByRole("region", { name: "整理交付 Node 详情" }).textContent,
    ).toContain("尝试2");
    expect(screen.getByText(/:02:03 · stage\.attempt/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "SkyMythos Resume" }));
    fireEvent.click(screen.getByRole("button", { name: "检查 整理交付 Node" }));
    expect(onResume).toHaveBeenCalledWith("deliver");
    expect(onSelectStage).toHaveBeenCalledWith("deliver");
    expect(screen.queryByRole("button", { name: "完整详情" })).toBeNull();
    expect(
      screen.getByRole("tablist", { name: "Node 详情视图" }).textContent,
    ).toBe("Agent能力文件");
  });

  it("does not invent queue timing or resume for a pending WorkNode", async () => {
    vi.mocked(getTaskObservabilityTrace).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "trace-empty",
      availability: "partial",
      spans: [],
      warnings: [],
    });
    renderExecutionOverview([
      { ...completedStage, status: "pending", attempt: 1, artifacts: [] },
    ]);
    expect(
      await screen.findByRole("region", { name: "整理交付 Node 详情" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: "文件" }));
    expect(
      screen.getByRole("region", { name: "整理交付 Node 详情" }).textContent,
    ).toContain("尝试1");
    expect(screen.queryByRole("button", { name: "SkyMythos Resume" })).toBeNull();
    expect(screen.getByRole("tab", { name: "Agent" })).toBeTruthy();
  });

  it("keeps Node detail as an inline disclosure instead of opening the legacy WorkNode workbench", async () => {
    renderExecutionOverview();

    expect(
      await screen.findByRole("region", { name: "整理交付 Node 详情" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "收起 Node 详情" }));
    expect(
      screen.queryByRole("region", { name: "整理交付 Node 详情" }),
    ).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "展开 Node 详情" }));

    expect(
      screen.getByRole("region", { name: "整理交付 Node 详情" }),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "完整详情" })).toBeNull();
    expect(screen.queryByRole("button", { name: "执行概览" })).toBeNull();
    expect(screen.getByRole("tablist", { name: "Node 详情视图" })).toBeTruthy();
  });

  it("matches the prototype Agent, Capabilities and Files detail tabs", () => {
    const { onOpenReview } = renderExecutionOverview();

    const tabs = screen.getByRole("tablist", { name: "Node 详情视图" });
    expect(
      within(tabs)
        .getByRole("tab", { name: "Agent" })
        .getAttribute("aria-selected"),
    ).toBe("true");
    expect(screen.getByRole("heading", { name: "gpt-5.3-codex" })).toBeTruthy();
    const inspector = screen.getByRole("complementary", {
      name: "Task 执行概览",
    });
    expectSemanticThemeClasses(inspector);
    fireEvent.click(within(tabs).getByRole("tab", { name: "能力" }));
    expect(screen.getByRole("heading", { name: "执行能力" })).toBeTruthy();
    expectSemanticThemeClasses(inspector);
    fireEvent.click(within(tabs).getByRole("tab", { name: "文件" }));
    expect(screen.getByText("delivery.md")).toBeTruthy();
    expectSemanticThemeClasses(inspector);
    expect(within(tabs).queryByRole("tab", { name: "Trace" })).toBeNull();
    expect(within(tabs).queryByRole("tab", { name: "工作区" })).toBeNull();

    expect(screen.queryByRole("button", { name: "执行概览" })).toBeNull();
    expect(
      screen.queryByRole("navigation", { name: "WorkNode 详情视图" }),
    ).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "变更" }));
    expect(onOpenReview).toHaveBeenCalledWith("deliver", "changes");
  });

  it("opens exact upstream input and current output files from the WorkNode detail", () => {
    const onOpenStageFile = vi.fn();
    const worknodes = [
      {
        ...completedStage,
        id: "review",
        title: "独立审查",
        dependsOn: [],
        inputs: [],
        outputs: ["reports/review.md"],
      },
      {
        ...completedStage,
        id: "delivery",
        title: "整理交付",
        dependsOn: ["review"],
        inputs: ["review.reports/review.md", "task.input"],
        outputs: ["delivery/final.md"],
      },
    ];
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <StageInspector
            workspaceId="platform-engineering"
            taskId="task-deliver"
            worknodes={worknodes}
            selectedWorkNodeId="delivery"
            taskStatus="completed"
            taskContext={taskContext}
            connected={false}
            onSelectStage={vi.fn()}
            onOpenReview={vi.fn()}
            onOpenStageFile={onOpenStageFile}
            onOpenTaskContext={vi.fn()}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "检查 整理交付 Node" }));
    fireEvent.click(screen.getByRole("tab", { name: "文件" }));
    fireEvent.click(
      screen.getByRole("button", { name: "打开输入文件 reports/review.md" }),
    );
    expect(onOpenStageFile).toHaveBeenCalledWith({
      kind: "input",
      workNodeId: "review",
      path: "reports/review.md",
    });
    fireEvent.click(
      screen.getByRole("button", { name: "打开输出文件 delivery/final.md" }),
    );
    expect(onOpenStageFile).toHaveBeenCalledWith({
      kind: "output",
      workNodeId: "delivery",
      path: "delivery/final.md",
    });
  });

  it("offers a reduced-motion-safe replay for the formal execution graph", () => {
    renderExecutionOverview();
    const replay = screen.getByRole("button", { name: "重放执行图动效" });
    fireEvent.click(replay);
    expect(
      screen
        .getByRole("region", { name: "Flow DAG 进度" })
        .getAttribute("data-replay"),
    ).toBe("active");
    expect(screen.getByTestId("execution-replay-progress").className).toContain(
      "motion-reduce:transition-none",
    );
  });

  it("atomically synchronizes the inspected WorkNode and Agent Session from the graph", () => {
    vi.mocked(getTaskObservabilityTrace).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "trace-running",
      availability: "partial",
      spans: [],
      warnings: [],
    });
    const { onSelectStage } = renderExecutionOverview([
      {
        ...completedStage,
        id: "scope",
        title: "理解后台需求",
        status: "completed",
        dependsOn: [],
      },
      {
        ...completedStage,
        id: "implement",
        title: "TDD 实现",
        status: "running",
        dependsOn: ["scope"],
      },
      {
        ...completedStage,
        id: "review",
        title: "独立审查",
        status: "pending",
        dependsOn: ["implement"],
      },
      {
        ...completedStage,
        id: "delivery",
        title: "整理交付",
        status: "pending",
        dependsOn: ["review"],
      },
    ]);

    for (const title of ["独立审查", "整理交付"]) {
      const overview = screen.getByRole("button", {
        name: `检查 ${title} Node`,
      });
      expect((overview as HTMLButtonElement).disabled).toBe(false);
      fireEvent.click(overview);
      expect(
        screen.getByRole("region", { name: `${title} Node 详情` }),
      ).toBeTruthy();
    }
    expect(onSelectStage.mock.calls).toEqual([["review"], ["delivery"]]);
    expect(screen.queryByRole("button", { name: "在会话中打开" })).toBeNull();
    expect(screen.queryByRole("button", { name: "完整详情" })).toBeNull();
  });

  it("defaults the Progress inspector to the active WorkNode instead of the historical Session selection", () => {
    renderExecutionOverview(
      [
        {
          ...completedStage,
          id: "scope",
          title: "理解需求",
          status: "completed",
          dependsOn: [],
        },
        {
          ...completedStage,
          id: "implement",
          title: "实现功能",
          status: "running",
          dependsOn: ["scope"],
        },
        {
          ...completedStage,
          id: "verify",
          title: "验收",
          status: "pending",
          dependsOn: ["implement"],
        },
      ],
      "scope",
    );

    expect(
      screen.getByRole("region", { name: "实现功能 Node 详情" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "检查 实现功能 Node" })
        .getAttribute("data-state"),
    ).toBe("inspected");
  });

  it("keeps two-dimensional camera panning local to the DAG and makes non-DAG detail panels shrinkable", () => {
    const addEventListener = vi.spyOn(
      HTMLDivElement.prototype,
      "addEventListener",
    );
    renderExecutionOverview([
      {
        ...completedStage,
        id: "scope",
        title: "理解需求",
        status: "completed",
        dependsOn: [],
      },
      {
        ...completedStage,
        id: "tests",
        title: "编写测试",
        status: "completed",
        dependsOn: ["scope"],
      },
      {
        ...completedStage,
        id: "implementation",
        title: "实现功能",
        status: "running",
        dependsOn: ["tests"],
      },
      {
        ...completedStage,
        id: "verify",
        title: "E2E 验收",
        status: "pending",
        dependsOn: ["implementation"],
      },
    ]);

    const inspector = screen.getByRole("complementary", {
      name: "Task 执行概览",
    });
    const dag = screen.getByRole("region", { name: "Flow DAG 进度" });
    expect(addEventListener).toHaveBeenCalledWith(
      "wheel",
      expect.any(Function),
      { passive: false },
    );
    const detail = screen.getByRole("tabpanel");
    expect(inspector.className).toContain("min-w-0");
    expect(inspector.className).toContain("overflow-x-hidden");
    expect(detail.className).toContain("min-w-0");
    expect(detail.className).toContain("overflow-x-hidden");

    const startX = Number(dag.getAttribute("data-camera-x"));
    const startY = Number(dag.getAttribute("data-camera-y"));
    const setPointerCapture = vi.fn();
    Object.defineProperty(dag, "setPointerCapture", {
      configurable: true,
      value: setPointerCapture,
    });
    Object.defineProperty(dag, "hasPointerCapture", {
      configurable: true,
      value: vi.fn(() => true),
    });
    Object.defineProperty(dag, "releasePointerCapture", {
      configurable: true,
      value: vi.fn(),
    });
    fireEvent.pointerDown(dag, { pointerId: 1, clientX: 160, clientY: 120 });
    expect(setPointerCapture).not.toHaveBeenCalled();
    fireEvent.pointerMove(dag, {
      pointerId: 1,
      clientX: 100,
      clientY: 80,
      buttons: 1,
    });
    expect(setPointerCapture).toHaveBeenCalledWith(1);
    fireEvent.pointerUp(dag, { pointerId: 1, clientX: 100, clientY: 80 });
    expect(Number(dag.getAttribute("data-camera-x"))).toBe(startX + 60);
    expect(Number(dag.getAttribute("data-camera-y"))).toBe(startY + 40);

    fireEvent.wheel(dag, { deltaY: 80, deltaX: 0 });
    expect(Number(dag.getAttribute("data-camera-y"))).toBe(startY + 120);
    fireEvent.wheel(dag, { deltaY: 3, deltaX: 0, deltaMode: 1 });
    expect(Number(dag.getAttribute("data-camera-y"))).toBe(startY + 168);
    expect(dag.className).toContain("overflow-hidden");
  });

  it("zooms the compact viewport without changing the shared DAG layout", () => {
    renderExecutionOverview([
      {
        ...completedStage,
        id: "scope",
        title: "理解需求",
        status: "completed",
        dependsOn: [],
      },
      {
        ...completedStage,
        id: "implement",
        title: "实现功能",
        status: "running",
        dependsOn: ["scope"],
      },
    ]);

    const miniDag = screen.getByRole("region", { name: "Flow DAG 进度" });
    const scopeNode = screen.getByRole("button", {
      name: "检查 理解需求 Node",
    });
    const scopePosition = `${scopeNode.style.left}:${scopeNode.style.top}`;
    const controls = screen.getByRole("navigation", { name: "小窗执行图缩放" });
    fireEvent.click(
      within(controls).getByRole("button", { name: "放大执行图" }),
    );
    expect(miniDag.getAttribute("data-camera-zoom")).toBe("1.1");
    expect(`${scopeNode.style.left}:${scopeNode.style.top}`).toBe(
      scopePosition,
    );
    fireEvent.click(
      within(controls).getByRole("button", { name: "重置执行图缩放" }),
    );
    expect(miniDag.getAttribute("data-camera-zoom")).toBe("1");
  });

  it("renders parallel dependencies in the same compact DAG level", () => {
    renderExecutionOverview([
      {
        ...completedStage,
        id: "scope",
        title: "理解需求",
        status: "completed",
        dependsOn: [],
      },
      {
        ...completedStage,
        id: "tests",
        title: "编写测试",
        status: "completed",
        dependsOn: ["scope"],
      },
      {
        ...completedStage,
        id: "implementation",
        title: "实现功能",
        status: "running",
        dependsOn: ["scope"],
      },
      {
        ...completedStage,
        id: "verify",
        title: "E2E 验收",
        status: "pending",
        dependsOn: ["tests", "implementation"],
      },
    ]);
    const testsNode = screen.getByRole("button", {
      name: "检查 编写测试 Node",
    });
    const implementationNode = screen.getByRole("button", {
      name: "检查 实现功能 Node",
    });
    expect(testsNode.style.left).toBe(implementationNode.style.left);
    expect(
      document.querySelectorAll('[data-slot="mini-execution-edges"] path'),
    ).toHaveLength(4);
    expect(screen.getByText("3 个拓扑层 · 1 组并行")).toBeTruthy();
    expect(screen.getAllByText("2 / 4 个 Node 完成")).toHaveLength(1);
    expect(screen.getAllByText("执行图")).toHaveLength(1);
  });

  it("shows node details inside fullscreen and closes the card before the graph", () => {
    const title = "完整的节点名称：实现所有执行图节点详情与响应式交互";
    renderExecutionOverview([
      { ...completedStage, id: "first", title, dependsOn: [], inputs: ["task.requirements"], outputs: ["reports/result.md"] },
      { id: "next", title: "等待验证", status: "pending", dependsOn: ["first"] },
    ]);
    fireEvent.click(screen.getByRole("button", { name: "全屏查看执行图" }));
    const graph = screen.getByRole("dialog", { name: "完整执行流程" });
    fireEvent.click(within(graph).getByRole("button", { name: `检查 ${title} Node` }));
    const card = screen.getByRole("dialog", { name: `${title} 基本信息` });
    expect(within(card).getByRole("heading", { name: title })).toBeTruthy();
    expect(within(card).getByText("已完成")).toBeTruthy();
    expect(within(card).getByText("task.requirements")).toBeTruthy();
    expect(within(card).getByText("reports/result.md")).toBeTruthy();
    expect(within(card).getByText("gpt-5.3-codex")).toBeTruthy();
    fireEvent.keyDown(card, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: `${title} 基本信息` })).toBeNull();
    expect(screen.getByRole("dialog", { name: "完整执行流程" })).toBeTruthy();
    fireEvent.click(within(graph).getByRole("button", { name: "检查 等待验证 Node" }));
    const next = screen.getByRole("dialog", { name: "等待验证 基本信息" });
    expect(within(next).getByText(title)).toBeTruthy();
    expect(within(next).getAllByText("未记录").length).toBeGreaterThan(0);
    fireEvent.click(within(next).getByRole("button", { name: "关闭节点信息" }));
    expect(screen.queryByRole("dialog", { name: "等待验证 基本信息" })).toBeNull();
    fireEvent.keyDown(graph, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "完整执行流程" })).toBeNull();
  });

  it("opens a full-screen graph with zoom, locate and escape controls", () => {
    renderExecutionOverview();
    const compact = screen.getByRole("region", { name: "Flow DAG 进度" });
    fireEvent.click(screen.getByRole("button", { name: "全屏查看执行图" }));
    const dialog = screen.getByRole("dialog", { name: "完整执行流程" });
    expect(dialog).toBeTruthy();
    const expanded = within(dialog).getByRole("region", {
      name: "完整 Flow DAG",
    });
    const startY = Number(expanded.getAttribute("data-camera-y"));
    fireEvent.wheel(expanded, { deltaY: 64, deltaX: 0 });
    expect(Number(expanded.getAttribute("data-camera-y"))).toBe(startY + 64);
    fireEvent.click(within(dialog).getByRole("button", { name: "放大执行图" }));
    expect(expanded.getAttribute("data-camera-zoom")).toBe("1.1");
    expect(compact.getAttribute("data-camera-zoom")).toBe("1.1");
    fireEvent.click(
      within(dialog).getByRole("button", { name: "定位当前 Node" }),
    );
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "完整执行流程" })).toBeNull();
  });

  it("keeps artifacts as an Overview drill-down instead of a peer tab", () => {
    const onChangeView = vi.fn();
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-deliver"
        worknodes={[completedStage]}
        stage={completedStage}
        selectedWorkNodeId="deliver"
        taskStatus="completed"
        taskContext={taskContext}
        mode="stage"
        view="Overview"
        connected={false}
        onChangeView={onChangeView}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    const navigation = screen.getByRole("tablist", {
      name: "WorkNode 详情视图",
    });
    expect(navigation.textContent).toBe("概览AgentTrace工作区");
    expect(screen.queryByRole("button", { name: "产物" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /delivery.md/ }));
    expect(onChangeView).toHaveBeenCalledWith("Artifacts");
  });

  it("presents the frozen Codex execution configuration instead of fixture metadata", () => {
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-deliver"
        worknodes={[completedStage]}
        stage={completedStage}
        selectedWorkNodeId="deliver"
        taskStatus="completed"
        taskContext={taskContext}
        mode="stage"
        view="Agent"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    expect(screen.getByRole("heading", { name: "gpt-5.3-codex" })).toBeTruthy();
    expect(screen.getByText("openai/gpt-5.3-codex")).toBeTruthy();
    expect(screen.queryByText("执行器")).toBeNull();
    expect(screen.queryByText("事件配置")).toBeNull();
    expect(screen.queryByText("模型协议")).toBeNull();
    expect(screen.queryByText("Agent Runtime")).toBeNull();
    expect(
      screen.getByRole("region", { name: "执行能力" }).textContent,
    ).toContain("mr-delivery@2.4.0");
    expect(
      screen.getByRole("region", { name: "执行能力" }).textContent,
    ).toContain("gitlab@3.2.0");
    const agentDefinition = document.querySelector(
      '[data-slot="agent-definition"]',
    ) as HTMLElement;
    expect(agentDefinition.className).not.toContain("rounded-2xl");
    expect(agentDefinition.className).not.toContain("border");
    expect(agentDefinition.className).not.toContain("bg-[");
    expect(screen.getByText("主 Agent")).toBeTruthy();

    const promptSection = document.querySelector(
      '[data-slot="agent-prompts"]',
    ) as HTMLElement;
    expect(promptSection.querySelectorAll('[data-slot="disclosure"]')).toHaveLength(2);
    expect(screen.queryByText("Prompt")).toBeNull();
    const userPromptDisclosure = screen
      .getByText("用户 Prompt")
      .closest('[data-slot="disclosure"]') as HTMLElement;
    const systemPromptDisclosure = screen
      .getByText("系统 Prompt")
      .closest('[data-slot="disclosure"]') as HTMLElement;
    expect(userPromptDisclosure).not.toBe(systemPromptDisclosure);
    expect(userPromptDisclosure.getAttribute("data-state")).toBe("closed");
    expect(systemPromptDisclosure.getAttribute("data-state")).toBe("closed");
    expect(systemPromptDisclosure.textContent).toContain(
      "平台运行时指令属于私有执行层",
    );
    fireEvent.click(within(userPromptDisclosure).getByText("用户 Prompt"));
    expect(userPromptDisclosure.getAttribute("data-state")).toBe("open");
    fireEvent.click(within(systemPromptDisclosure).getByText("系统 Prompt"));
    expect(systemPromptDisclosure.getAttribute("data-state")).toBe("open");
    expect(screen.getByRole("region", { name: "Subagent" })).toBeTruthy();
    expect(screen.getByText("contract-checker")).toBeTruthy();
    expect(agentDefinition.querySelectorAll("article")).toHaveLength(0);
    expect(screen.queryByText("FakeDriver")).toBeNull();
    expect(screen.queryByText("Claude Sonnet 4.5")).toBeNull();
    expect(screen.queryByText("Runtime")).toBeNull();
    expect(screen.queryByText("Capabilities")).toBeNull();
  });

  it("wraps Prompt previews at ten lines and keeps the complete text reachable in a dialog", () => {
    const longPrompt = [
      "Create the final technical design delivery.",
      ...Array.from(
        { length: 11 },
        (_, index) => `Line ${index + 2}: ${"requirement".repeat(16)}`,
      ),
    ].join("\n");
    const stage = {
      ...completedStage,
      agent: { ...completedStage.agent!, prompt: longPrompt },
    };
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-deliver"
        worknodes={[stage]}
        stage={stage}
        selectedWorkNodeId="deliver"
        taskStatus="completed"
        taskContext={taskContext}
        mode="stage"
        view="Agent"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    const userPreview = document.querySelector(
      '[data-slot="prompt-preview"][data-prompt-kind="user"]',
    ) as HTMLElement;
    expect(userPreview.className).toContain("whitespace-pre-wrap");
    expect(userPreview.className).toContain("[overflow-wrap:anywhere]");
    expect(userPreview.className).toContain("line-clamp-[10]");

    const userFullTextButton = screen.getByRole("button", {
      name: "放大查看 用户 Prompt 全文",
    });
    fireEvent.click(userFullTextButton);
    const userDialog = screen.getByRole("dialog", {
      name: "用户 Prompt 全文",
    });
    const dialogText = userDialog.querySelector(
      '[data-slot="prompt-full-text"]',
    ) as HTMLElement;
    expect(dialogText.textContent).toBe(longPrompt);
    expect(dialogText.className).toContain("[overflow-wrap:anywhere]");
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "用户 Prompt 全文" })).toBeNull();

    const systemPromptDisclosure = screen
      .getByText("系统 Prompt")
      .closest('[data-slot="disclosure"]') as HTMLElement;
    fireEvent.click(within(systemPromptDisclosure).getByText("系统 Prompt"));
    fireEvent.click(
      within(systemPromptDisclosure).getByRole("button", {
        name: "放大查看 系统 Prompt 全文",
      }),
    );
    const systemDialog = screen.getByRole("dialog", {
      name: "系统 Prompt 全文",
    });
    expect(systemDialog.textContent).toContain("平台运行时指令属于私有执行层");
  });

  it("keeps an unbound capability type visible without rendering an empty tag group", () => {
    const reviewStage = {
      ...completedStage,
      id: "review",
      title: "独立审查",
      agent: { ...completedStage.agent!, mcp: [] },
    };
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-review"
        worknodes={[reviewStage]}
        stage={reviewStage}
        selectedWorkNodeId="review"
        taskStatus="completed"
        taskContext={taskContext}
        mode="stage"
        view="Agent"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    expect(screen.getByText("未绑定 MCP")).toBeTruthy();
  });

  it("does not invent Agent configuration for a historical WorkNode without a frozen projection", () => {
    const historicalStage = { ...completedStage, agent: undefined };
    render(
      <StageInspector
        workspaceId="platform-engineering"
        taskId="task-history"
        worknodes={[historicalStage]}
        stage={historicalStage}
        selectedWorkNodeId="deliver"
        taskStatus="completed"
        taskContext={taskContext}
        mode="stage"
        view="Agent"
        connected={false}
        onChangeView={vi.fn()}
        onSelectStage={vi.fn()}
        onOpenTopology={vi.fn()}
        onBackToOverview={vi.fn()}
        onOpenTaskContext={vi.fn()}
      />,
    );

    expect(
      screen.getByRole("heading", { name: "执行配置未记录" }),
    ).toBeTruthy();
    expect(screen.getByText(/无法可靠还原本次执行配置/)).toBeTruthy();
    expect(screen.queryByText("FakeDriver")).toBeNull();
    expect(screen.queryByText("Claude Sonnet 4.5")).toBeNull();
  });

  it("shows the exact Attempt Agent call trace and links to Metrics", async () => {
    vi.mocked(getTaskObservabilityOverview).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "1b6a3534aaaa3d21f4ec09ae6141f772",
      availability: "available",
      status: "completed",
      flowId: "feature-delivery",
      flowVersion: "1.4.2",
      startedAt: "2026-08-13T00:00:00Z",
      endedAt: "2026-08-13T00:01:04.400Z",
      durationMs: 64_400,
      completedStages: 1,
      failedStages: 0,
      attempts: 1,
      agentTurns: 1,
      llmCalls: 1,
      toolCalls: 10,
      toolErrors: 0,
      tokens: {
        input: 100_000,
        output: 20_000,
        reasoning: 4_000,
        cacheRead: 400,
        cacheWrite: 30,
      },
      cost: { available: true, currency: "USD", estimatedUsd: 0.42, calls: 1 },
      warnings: [],
      worknodes: [
        {
          workNodeId: "deliver",
          title: "整理交付",
          status: "completed",
          attempt: 1,
          durationMs: 64_400,
          agentTurns: 1,
          llmCalls: 1,
          toolCalls: 10,
          toolErrors: 0,
          tokens: {
            input: 100_000,
            output: 20_000,
            reasoning: 4_000,
            cacheRead: 400,
            cacheWrite: 30,
          },
          cost: {
            available: true,
            currency: "USD",
            estimatedUsd: 0.42,
            calls: 1,
          },
        },
      ],
    });
    vi.mocked(getTaskObservabilityTrace).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "1b6a3534aaaa3d21f4ec09ae6141f772",
      availability: "available",
      warnings: [],
      spans: [
        {
          id: "stage",
          name: "stage.attempt",
          status: "ok",
          workNodeId: "deliver",
          attempt: 1,
          startedAt: "2026-08-13T00:00:00Z",
          endedAt: "2026-08-13T00:01:04.400Z",
          durationMs: 64_400,
          attributes: {},
          tokens: {
            input: 0,
            output: 0,
            reasoning: 0,
            cacheRead: 0,
            cacheWrite: 0,
          },
          cost: { available: false, source: "unknown" },
        },
        {
          id: "session",
          parentId: "stage",
          name: "agent.session",
          status: "ok",
          workNodeId: "deliver",
          attempt: 1,
          sessionId: "session-1",
          startedAt: "2026-08-13T00:00:01Z",
          endedAt: "2026-08-13T00:01:03Z",
          durationMs: 62_000,
          attributes: {},
          tokens: {
            input: 0,
            output: 0,
            reasoning: 0,
            cacheRead: 0,
            cacheWrite: 0,
          },
          cost: { available: false, source: "unknown" },
        },
        {
          id: "llm",
          parentId: "session",
          name: "llm.call",
          status: "ok",
          workNodeId: "deliver",
          attempt: 1,
          sessionId: "session-1",
          startedAt: "2026-08-13T00:00:02Z",
          endedAt: "2026-08-13T00:00:03Z",
          durationMs: 1000,
          modelId: "claude-sonnet",
          attributes: {},
          tokens: {
            input: 100_000,
            output: 20_000,
            reasoning: 4_000,
            cacheRead: 400,
            cacheWrite: 30,
          },
          cost: { available: true, source: "catalog_inferred", totalUsd: 0.42 },
        },
      ],
    });
    renderTrace();

    const summary = await screen.findByRole("region", {
      name: "Attempt Trace 详情",
    });
    expect(summary.textContent).toContain("64.4s");
    expect(summary.textContent).toContain("124,430");
    expect(
      screen.getByRole("table", { name: "Attempt 1 Agent 调用 Trace" })
        .textContent,
    ).toContain("llm.call");
    expect(screen.getByText("claude-sonnet")).toBeTruthy();
    expect(screen.getByTitle("1b6a3534aaaa3d21f4ec09ae6141f772")).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "查看完整 Trace" }).getAttribute("href"),
    ).toBe(
      "/w/platform-engineering/tasks/task-deliver/observability?tab=trace&stage=deliver&attempt=1",
    );
    expect(
      screen.getByRole("link", { name: "查看 Metrics" }).getAttribute("href"),
    ).toBe(
      "/w/platform-engineering/tasks/task-deliver/observability?tab=metrics",
    );
    expectSemanticThemeClasses(summary);
  });

  it("keeps a real no-data Trace state without placeholder metrics", async () => {
    vi.mocked(getTaskObservabilityOverview).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "trace-empty",
      availability: "partial",
      status: "completed",
      flowId: "feature-delivery",
      flowVersion: "1.4.2",
      startedAt: "2026-08-13T00:00:00Z",
      durationMs: 0,
      completedStages: 0,
      failedStages: 0,
      attempts: 0,
      agentTurns: 0,
      llmCalls: 0,
      toolCalls: 0,
      toolErrors: 0,
      tokens: {
        input: 0,
        output: 0,
        reasoning: 0,
        cacheRead: 0,
        cacheWrite: 0,
      },
      cost: { available: false, calls: 0 },
      worknodes: [],
      warnings: [],
    });
    vi.mocked(getTaskObservabilityTrace).mockResolvedValue({
      taskId: "task-deliver",
      traceId: "trace-empty",
      availability: "partial",
      spans: [],
      warnings: [],
    });
    renderTrace();

    expect(await screen.findByText("Trace 暂不可用")).toBeTruthy();
    expect(screen.queryByText("Duration")).toBeNull();
    expect(screen.queryByRole("link", { name: "查看完整 Trace" })).toBeNull();
  });
});
