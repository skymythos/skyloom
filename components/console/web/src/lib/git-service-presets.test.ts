import { describe, expect, it } from "vitest";
import { gitServiceAPIURL, updateGitServiceProvider, updateGitServiceURL } from "./git-service-presets";
import type { GitConnector } from "./types";

const github: GitConnector = { id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 };

describe("Git site presets", () => {
  it.each([
    ["github", "https://GitHub.com:443/", "https://api.github.com"],
    ["github", "https://git.company.example/", "https://git.company.example/api/v3"],
    ["gitlab", "https://gitlab.com", "https://gitlab.com/api/v4"],
    ["gitlab", "https://git.company.example/gitlab/", "https://git.company.example/gitlab/api/v4"],
  ] as const)("fills %s API for %s", (provider, base, expected) => {
    expect(gitServiceAPIURL(provider, base)).toBe(expected);
  });

  it("changes the preset with the site and preserves a custom API URL", () => {
    const company = updateGitServiceURL(github, "https://git.company.example");
    expect(company.apiBaseUrl).toBe("https://git.company.example/api/v3");
    const custom = { ...company, apiBaseUrl: "https://proxy.company.example/git-api" };
    expect(updateGitServiceURL(custom, "https://new.company.example").apiBaseUrl).toBe(custom.apiBaseUrl);
  });

  it("switches public presets and keeps self-hosted site names and URLs", () => {
    expect(updateGitServiceProvider(github, "gitlab")).toMatchObject({ name: "GitLab.com", baseUrl: "https://gitlab.com", apiBaseUrl: "https://gitlab.com/api/v4" });
    const company = { ...github, name: "Company Git", baseUrl: "https://git.company.example" };
    expect(updateGitServiceProvider(company, "gitlab")).toMatchObject({ name: "Company Git", baseUrl: company.baseUrl, apiBaseUrl: "https://git.company.example/api/v4" });
  });
});
