// @vitest-environment jsdom

import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AgentAvatar, AssistantAvatar, AgentAvatarIcon, agentAvatarAnimation, agentAvatarStates } from "./agent-avatar";
import { InteractionScope } from "./ui/interaction-boundary";

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe("AgentAvatar", () => {
  it("maps every product state to its animation token and preserves requested size", () => {
    const { container, rerender } = render(<AgentAvatar label="Agent 状态" state="idle" size={44} />);
    const frame = container.querySelector("[data-state='idle']");
    expect(screen.getByRole("img", { name: "Agent 状态" })).toBeTruthy();
    expect(frame?.getAttribute("data-state")).toBe("idle");
    expect(frame?.getAttribute("data-animation")).toBe("idle");
    expect(frame?.querySelector(".fusion-avatar-svg")?.getAttribute("width")).toBe("44");
    expect(frame?.querySelector(".fusion-avatar-svg")?.getAttribute("height")).toBe("44");

    for (const state of agentAvatarStates) {
      rerender(<AgentAvatar label="Agent 状态" state={state} size={44} />);
      const nextFrame = container.querySelector(`[data-state='${state}']`);
      expect(nextFrame?.getAttribute("data-state")).toBe(state);
      expect(nextFrame?.getAttribute("data-animation")).toBe(agentAvatarAnimation[state]);
    }
  });

  it("助手各状态使用珊瑚红方体，执行 Agent 使用纯黑圆体", () => {
    const { container, rerender } = render(<AssistantAvatar label="智能助手" size={44} />);
    for (const state of agentAvatarStates) {
      rerender(<AssistantAvatar label="智能助手" state={state} size={44} />);
      expect(container.querySelector('[data-avatar-identity="assistant"]')).toBeTruthy();
      expect(container.querySelector(".fusion-avatar")).toBeTruthy();
      expect(container.querySelector(".fusion-avatar-svg")?.innerHTML).toContain("#e65c5c");
      expect(container.querySelector("[data-animation]")?.getAttribute("data-animation")).toBe(agentAvatarAnimation[state]);
      expect(screen.getByRole("img", { name: "智能助手" })).toBeTruthy();
    }
    rerender(<AgentAvatar label="执行 Agent" />);
    expect(container.querySelector('[data-avatar-identity="agent"]')).toBeTruthy();
    expect(container.querySelector(".fusion-avatar")).toBeTruthy();
    expect(container.querySelector(".fusion-avatar-svg")?.innerHTML).toContain("#000000");
    expect(container.querySelector(".fusion-avatar-svg")?.innerHTML).not.toContain("#e65c5c");
  });

  it("keeps a static AssistantAvatar decorative and preserves its requested size", () => {
    const { container } = render(<AssistantAvatar animated={false} size={24} />);
    expect(container.querySelector('[data-avatar-identity="assistant"]')?.getAttribute("aria-hidden")).toBe("true");
    expect(container.querySelector(".fusion-avatar-svg")?.getAttribute("width")).toBe("24");
    expect(container.querySelector(".fusion-avatar-svg")?.getAttribute("height")).toBe("24");
    expect(container.querySelector(".fusion-avatar-svg")?.innerHTML).toContain("#e65c5c");
    expect(container.querySelector("[data-animated]")?.getAttribute("data-animated")).toBe("false");
  });

  it("stays decorative when used as a navigation icon", () => {
    const { container } = render(<AgentAvatarIcon className="nav-avatar" size={14} />);
    const frame = container.querySelector("[data-state='idle']");
    expect(frame?.getAttribute("aria-hidden")).toBe("true");
    expect(frame?.classList.contains("nav-avatar")).toBe(true);
    expect(frame?.getAttribute("data-state")).toBe("idle");
    expect(frame?.querySelector(".fusion-avatar-svg")).toBeTruthy();
  });

  it.each(["agent", "assistant"] as const)("后台 %s 头像暂停动画，激活恢复且保留节点、尺寸和身份", (identity) => {
    const frame = (inactive: boolean, animated = true) => (
      <InteractionScope blocked={inactive}>
        <AgentAvatar identity={identity} state="working" label="标签助手" size={44} animated={animated} />
      </InteractionScope>
    );
    const view = render(frame(false));
    const avatar = view.container.querySelector(`[data-avatar-identity="${identity}"]`);
    const image = screen.getByRole("img", { name: "标签助手" });
    expect(avatar?.getAttribute("data-animated")).toBe("true");

    view.rerender(frame(true));
    expect(avatar?.getAttribute("data-animated")).toBe("false");
    expect(view.container.querySelector(`[data-avatar-identity="${identity}"]`)).toBe(avatar);
    expect(screen.getByRole("img", { name: "标签助手" })).toBe(image);
    expect(avatar?.querySelector(".fusion-avatar-svg")?.getAttribute("width")).toBe("44");
    expect(avatar?.getAttribute("data-state")).toBe("working");

    view.rerender(frame(false));
    expect(avatar?.getAttribute("data-animated")).toBe("true");
    expect(screen.getByRole("img", { name: "标签助手" })).toBe(image);

    view.rerender(frame(false, false));
    expect(avatar?.getAttribute("data-animated")).toBe("false");
    view.rerender(frame(true, false));
    view.rerender(frame(false, false));
    expect(avatar?.getAttribute("data-animated")).toBe("false");
  });
});

it("屏外头像暂停动画，进入视口后恢复同一SVG节点", () => {
  let intersect: IntersectionObserverCallback = () => {};
  let target: Element;
  const disconnect = vi.fn();
  vi.stubGlobal("IntersectionObserver", class {
    constructor(callback: IntersectionObserverCallback) { intersect = callback; }
    observe(element: Element) { target = element; }
    disconnect = disconnect;
  });

  const view = render(<AgentAvatar state="working" label="可见助手" />);
  const avatar = view.container.querySelector("[data-avatar-identity='agent']");
  const image = screen.getByRole("img", { name: "可见助手" });
  const visible = (isIntersecting: boolean) => act(() => intersect([{ target, isIntersecting } as IntersectionObserverEntry], {} as IntersectionObserver));

  expect(avatar?.getAttribute("data-animated")).toBe("false");
  visible(true);
  expect(avatar?.getAttribute("data-animated")).toBe("true");
  visible(false);
  expect(avatar?.getAttribute("data-animated")).toBe("false");
  expect(screen.getByRole("img", { name: "可见助手" })).toBe(image);
  visible(true);
  expect(avatar?.getAttribute("data-animated")).toBe("true");
  view.unmount();
  expect(disconnect).toHaveBeenCalledOnce();
});

it("多头像共享同一个视口观察器并在全部卸载后统一释放", () => {
  let intersect: IntersectionObserverCallback = () => {};
  let instances = 0;
  const observe = vi.fn();
  const unobserve = vi.fn();
  const disconnect = vi.fn();
  vi.stubGlobal("IntersectionObserver", class {
    constructor(callback: IntersectionObserverCallback) {
      instances += 1;
      intersect = callback;
    }
    observe = observe;
    unobserve = unobserve;
    disconnect = disconnect;
  });

  const view = render(<>
    <AgentAvatar state="working" label="头像一" />
    <AgentAvatar identity="assistant" state="working" label="头像二" />
  </>);
  expect(instances).toBe(1);
  expect(observe).toHaveBeenCalledTimes(2);
  const [firstTarget, secondTarget] = observe.mock.calls.map(([element]) => element as Element);
  expect(firstTarget.getAttribute("data-animated")).toBe("false");
  expect(secondTarget.getAttribute("data-animated")).toBe("false");

  act(() => intersect([{ target: secondTarget, isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver));
  expect(firstTarget.getAttribute("data-animated")).toBe("false");
  expect(secondTarget.getAttribute("data-animated")).toBe("true");

  view.rerender(<AgentAvatar state="working" label="头像一" />);
  expect(unobserve).toHaveBeenCalledWith(secondTarget);
  expect(disconnect).not.toHaveBeenCalled();

  view.unmount();
  expect(unobserve).toHaveBeenCalledWith(firstTarget);
  expect(disconnect).toHaveBeenCalledOnce();
});
