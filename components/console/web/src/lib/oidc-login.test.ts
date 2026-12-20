import { afterEach, expect, it, vi } from "vitest";
import { isOIDCResumeDestination, navigateLoginDestination } from "./oidc-login";

afterEach(() => vi.unstubAllGlobals());

it("resumes only the opaque OIDC transaction through a server navigation", () => {
  const assign = vi.fn();
  const navigate = vi.fn();
  vi.stubGlobal("window", { location: { assign } });
  const target = "/oidc/resume?id=" + "a".repeat(43);
  navigateLoginDestination(target, navigate);
  expect(assign).toHaveBeenCalledExactlyOnceWith(target);
  expect(navigate).not.toHaveBeenCalled();
  navigateLoginDestination("/account/login-methods", navigate);
  expect(navigate).toHaveBeenCalledExactlyOnceWith("/account/login-methods", { replace: true });
});

it.each([null, "https://attacker.example/oidc/resume?id=x", "//attacker.example", "/oidc/authorize?redirect_uri=https://attacker.example", "/oidc/resume?id=" + "a".repeat(43) + "&next=//attacker.example", "/oidc/resume?id=../secret", "/oidc/resume?id=" + "a".repeat(42)])("rejects an unsafe resume destination %s", (target) => {
  expect(isOIDCResumeDestination(target)).toBe(false);
});
