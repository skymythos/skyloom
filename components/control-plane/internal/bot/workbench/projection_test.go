package workbench

import (
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestObservedSnapshotFlagsDelayedProjectionWithoutPersistingIt(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	fresh := api.ProjectWorkbenchSnapshot{ObservedAt: now, Watermark: 8}
	for _, drift := range []time.Duration{-time.Minute, time.Minute} {
		view := ObservedSnapshot(fresh, now.Add(drift))
		if !view.Stale || view.StaleReason != "observation_delayed" || view.Watermark != fresh.Watermark {
			t.Fatalf("unreliable timestamp treated as current: %+v", view)
		}
	}
	if fresh.Stale || ObservedSnapshot(fresh, now.Add(30*time.Second)).Stale {
		t.Fatal("fresh projection modified")
	}
	fresh.Stale, fresh.StaleReason = true, "source_unavailable"
	if got := ObservedSnapshot(fresh, now.Add(time.Hour)); got.StaleReason != fresh.StaleReason {
		t.Fatal("background failure reason lost")
	}
}

func TestEventPageOnlyAdvancesThroughCurrentContiguousHistory(t *testing.T) {
	scope := api.ProjectWorkbenchScope{Key: "key", WorkspaceID: "ws", ProjectID: "p", ParentConversationID: "main", RuntimeGeneration: 3}
	latest := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: scope, Watermark: 4, Stale: true}
	event := api.ProjectWorkbenchEvent{SchemaVersion: 1, ScopeKey: scope.Key, ProjectSequence: 3}
	page := api.ProjectWorkbenchEvents{SchemaVersion: 1, Scope: scope, NextCursor: 3, Watermark: 4, Events: []api.ProjectWorkbenchEvent{event}, Snapshot: &latest}
	if result := EventPage(latest, 2, page); result.ResetRequired || result.Snapshot != nil || len(result.Events) != 1 {
		t.Fatalf("intermediate event exposed future snapshot: %+v", result)
	}
	page.Events = nil
	page.NextCursor = 4
	if result := EventPage(latest, 4, page); result.ResetRequired || result.Snapshot == nil || !result.Snapshot.Stale {
		t.Fatalf("missing latest telemetry: %+v", result)
	}
	for name, mutate := range map[string]func(*api.ProjectWorkbenchEvents){
		"scope":     func(p *api.ProjectWorkbenchEvents) { p.Scope.RuntimeGeneration++ },
		"gap":       func(p *api.ProjectWorkbenchEvents) { p.Events[0].ProjectSequence++ },
		"missing":   func(p *api.ProjectWorkbenchEvents) { p.Events = nil; p.NextCursor = 2 },
		"cursor":    func(p *api.ProjectWorkbenchEvents) { p.NextCursor++ },
		"watermark": func(p *api.ProjectWorkbenchEvents) { p.Watermark++ },
		"event":     func(p *api.ProjectWorkbenchEvents) { p.Events[0].ScopeKey = "other" },
		"early":     func(p *api.ProjectWorkbenchEvents) { p.Events[0].Snapshot = &latest },
		"foreign thread": func(p *api.ProjectWorkbenchEvents) {
			other := latest
			other.Watermark = 3
			other.Threads = []api.Thread{{ProjectID: "other"}}
			p.Events[0].Snapshot = &other
		},
	} {
		p := page
		p.Events = []api.ProjectWorkbenchEvent{event}
		p.NextCursor = 3
		mutate(&p)
		if got := EventPage(latest, 2, p); !got.ResetRequired || got.Scope != scope || got.Snapshot != nil || len(got.Events) != 0 || got.NextCursor != 0 {
			t.Errorf("%s returned unsafe history: %+v", name, got)
		}
	}
}
