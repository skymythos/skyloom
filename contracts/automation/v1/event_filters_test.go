package automation

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEventFiltersRemainBoundToEventTriggers(t *testing.T) {
	trigger := &Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.pull_request.opened"}, Subject: "acme/widgets", Filters: &EventFilters{Branch: "release/2026", Label: "needs, review"}}
	if err := ValidateTrigger(trigger); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(trigger)
	if err != nil {
		t.Fatal(err)
	}
	var restored Trigger
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Filters == nil || *restored.Filters != *trigger.Filters {
		t.Fatalf("filters lost: %s", raw)
	}
	restored.Kind = TriggerManual
	restored.ConnectorID, restored.Subject = "", ""
	restored.EventTypes = nil
	if err = ValidateTrigger(&restored); err == nil {
		t.Fatal("switching to manual retained ineffective filters")
	}
	trigger.Filters.Branch = "../main"
	if err = ValidateTrigger(trigger); err == nil {
		t.Fatal("unsafe branch accepted")
	}
	trigger.Filters = &EventFilters{Label: strings.Repeat("a", 201)}
	if err = ValidateTrigger(trigger); err == nil {
		t.Fatal("oversized label accepted")
	}
}

func TestAbsentFiltersPreserveLegacyTriggerJSON(t *testing.T) {
	raw, err := json.Marshal(Trigger{Kind: TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"kind":"event","connectorId":"github-com","eventTypes":["github.push"]}` {
		t.Fatalf("legacy revision JSON changed: %s", raw)
	}
}
