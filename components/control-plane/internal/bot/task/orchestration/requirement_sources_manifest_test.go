package remotetask

import (
	"fmt"
	"testing"
)

// TestManifestRequirementSourcesAcceptTrackerWorkItems 核对 create-task → manifest
// 链路对 tracker WorkItem 的受理：服务端没有“只接受 Git provider”的校验，Linear/Jira
// 生成 <provider>-issue 需求来源，GitHub/GitLab 仍归为 git-issue；没有 URI 的工作项
// 不进入 manifest（避免生成无法解析的来源）。
func TestManifestRequirementSourcesAcceptTrackerWorkItems(t *testing.T) {
	request := CreateRequest{WorkItems: []WorkItem{
		{Provider: "GitHub", Key: "acme/widgets#1", Title: "Fix build", URI: "https://github.com/acme/widgets/issues/1", Status: "open"},
		{Provider: "Linear", Key: "ENG-42", Title: "Add exports", URI: "https://linear.app/acme/issue/ENG-42/add-exports", Status: "started"},
		{Provider: "Jira", Key: "DAL-7", Title: "Data retention", URI: "https://acme.atlassian.net/browse/DAL-7", Status: "In Progress"},
		{Provider: "Linear", Key: "ENG-0", Title: "Dropped without URI", Status: "open"},
	}}
	sources := manifestRequirementSources(request)
	if len(sources) != 3 {
		t.Fatalf("manifest requirement sources = %#v", sources)
	}
	want := []struct{ kind, connector, title, address, key string }{
		{"git-issue", "github-issue", "Fix build", "https://github.com/acme/widgets/issues/1", "acme/widgets#1"},
		{"linear-issue", "linear-issue", "Add exports", "https://linear.app/acme/issue/ENG-42/add-exports", "ENG-42"},
		{"jira-issue", "jira-issue", "Data retention", "https://acme.atlassian.net/browse/DAL-7", "DAL-7"},
	}
	for index, expected := range want {
		source := sources[index]
		if source.ID != fmt.Sprintf("work-item-%d", index+1) || source.Kind != expected.kind || source.Title != expected.title || !source.Required {
			t.Fatalf("source[%d] = %#v", index, source)
		}
		if source.Connector == nil || source.Connector.Name != expected.connector || source.Connector.Address != expected.address || source.Connector.Version != "1.0.0" || source.Connector.Authentication.TokenFromSystemEnv != "FUSION_REQUIREMENT_CONNECTOR_TOKEN" {
			t.Fatalf("source[%d] connector = %#v", index, source.Connector)
		}
		if source.Locator["key"] != expected.key || source.Locator["url"] != expected.address {
			t.Fatalf("source[%d] locator = %#v", index, source.Locator)
		}
	}

	// 需求快照预检路径把 provider 原文保留为 Source 供诊断；kind 固定为 work-item，
	// version 使用 provider 的 issue 状态。
	intents := requirementSourceIntents(request)
	if len(intents) != 4 {
		t.Fatalf("preflight intents = %#v", intents)
	}
	if intents[1].Source != "Linear" || intents[1].Kind != "work-item" || intents[1].Version != "started" || intents[1].ID != "work-item-2" {
		t.Fatalf("linear intent = %#v", intents[1])
	}
	if intents[2].Source != "Jira" || intents[2].Version != "In Progress" {
		t.Fatalf("jira intent = %#v", intents[2])
	}
}
