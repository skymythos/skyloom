import { describe, expect, it } from "vitest";
import type { ConnectorEventType } from "../../api/generated/models";
import { EVENT_PROVIDER_LABEL_KEY, EVENT_PROVIDERS, catalogEvents, eventConnectors, eventFamily, eventMappingFields, eventProvider, filterEventTypes, groupEventTypes, isEventProvider, sameNameMapping, withoutEmptyMapping } from "./event-rules";
import type { EventConnector } from "./contract";
import { SEED_CONNECTOR_EVENT_CATALOG } from "./test/mock-seed";

const source = (id: string, provider: string, ready = true): EventConnector => ({ id, name: id, provider, ready, ...(ready ? {} : { reason: "disabled" }) });

describe("event connectors", () => {
  it("keeps readiness and unavailable sources while sorting supported providers", () => {
    expect(eventConnectors([
      source("platform-bot-test", "lark"), source("jira-site", "jira"), source("gitlab-com", "gitlab"), source("linear-com", "linear"),
      source("github-off", "github", false), source("github-com", "github"),
    ])).toEqual([
      source("github-off", "github", false),
      source("github-com", "github"),
      source("linear-com", "linear"),
      source("jira-site", "jira"),
    ]);
    expect(eventConnectors([])).toEqual([]);
  });
  it("knows the providers the event catalog supports", () => {
    expect(EVENT_PROVIDERS).toEqual(["github", "linear", "jira"]);
    expect(EVENT_PROVIDERS.every((provider) => isEventProvider(provider))).toBe(true);
    expect(isEventProvider("slack")).toBe(false);
    expect(Object.keys(EVENT_PROVIDER_LABEL_KEY)).toEqual(["github", "linear", "jira"]);
  });
  it("derives the provider from the connector, then from saved event types, then GitHub", () => {
    expect(eventProvider("linear", [])).toBe("linear");
    expect(eventProvider(undefined, ["jira.issue_created"])).toBe("jira");
    expect(eventProvider("gitlab", ["github.push"])).toBe("github");
    expect(eventProvider(undefined, [])).toBe("github");
  });
});

describe("event families", () => {
  const events: ConnectorEventType[] = [
    { type: "github.push", description: "", fields: [] },
    { type: "github.pull_request.opened", description: "", fields: [] },
    { type: "github.pull_request.closed", description: "", fields: [] },
    { type: "github.issues.opened", description: "", fields: [] },
  ];
  it("reads the family from the exact type for three-segment and two-segment providers", () => {
    expect(eventFamily("github.pull_request.opened")).toBe("pull_request");
    expect(eventFamily("linear.issue.create")).toBe("issue");
    expect(eventFamily("github.push")).toBe("push");
    expect(eventFamily("jira.issue_created")).toBe("issue");
    expect(eventFamily("jira.worklog_updated")).toBe("worklog");
    expect(eventFamily("standalone")).toBe("standalone");
  });
  it("groups by family in catalog order", () => {
    expect(groupEventTypes(events).map((group) => [group.family, group.events.map((event) => event.type)])).toEqual([
      ["push", ["github.push"]],
      ["pull_request", ["github.pull_request.opened", "github.pull_request.closed"]],
      ["issues", ["github.issues.opened"]],
    ]);
  });
  it("filters by the exact type, ignoring case and outer spaces", () => {
    expect(filterEventTypes(events, "PULL_REQUEST").map((event) => event.type)).toEqual(["github.pull_request.opened", "github.pull_request.closed"]);
    expect(filterEventTypes(events, "  ")).toBe(events);
    expect(filterEventTypes(events, "missing")).toEqual([]);
  });
});

describe("catalog lookups", () => {
  it("returns the events of the provider or nothing", () => {
    expect(catalogEvents(SEED_CONNECTOR_EVENT_CATALOG, "github").map((event) => event.type)).toContain("github.pull_request.opened");
    expect(catalogEvents(SEED_CONNECTOR_EVENT_CATALOG, "linear").map((event) => event.type)).toContain("linear.issue.create");
    expect(catalogEvents(SEED_CONNECTOR_EVENT_CATALOG, "jira").map((event) => event.type)).toContain("jira.issue_created");
    expect(catalogEvents(SEED_CONNECTOR_EVENT_CATALOG, "slack")).toEqual([]);
    expect(catalogEvents(undefined, "github")).toEqual([]);
  });
});

describe("event mapping", () => {
  const github = catalogEvents(SEED_CONNECTOR_EVENT_CATALOG, "github");
  it("collects the flat fields of the selected event types once", () => {
    const fields = eventMappingFields(github, ["github.pull_request.opened", "github.pull_request.closed"]);
    expect(fields.map((field) => field.name)).toEqual(["action", "repository", "number", "title", "author", "body"]);
    expect(eventMappingFields(github, [])).toEqual([]);
  });
  it("maps parameters to event fields with the same name", () => {
    const fields = eventMappingFields(github, ["github.pull_request.opened"]);
    expect(sameNameMapping(fields, [{ name: "title" }, { name: "text" }, { name: "author" }])).toEqual({ title: "title", author: "author" });
    // 已有映射保留，不覆盖用户的选择。
    expect(sameNameMapping(fields, [{ name: "title" }], { title: "pull_request.title" })).toEqual({ title: "pull_request.title" });
  });
  it("drops parameters without a field", () => {
    expect(withoutEmptyMapping({ title: "title", text: "" })).toEqual({ title: "title" });
    expect(withoutEmptyMapping({})).toEqual({});
  });
});
