package workbench

import (
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const observationTolerance = 30 * time.Second

func ObservedSnapshot(snapshot api.ProjectWorkbenchSnapshot, now time.Time) api.ProjectWorkbenchSnapshot {
	age := now.Sub(snapshot.ObservedAt)
	if !snapshot.Stale && (age > observationTolerance || age < -observationTolerance) {
		snapshot.Stale = true
		snapshot.StaleReason = "observation_delayed"
	}
	return snapshot
}

func Reset(scope api.ProjectWorkbenchScope) api.ProjectWorkbenchEvents {
	return api.ProjectWorkbenchEvents{SchemaVersion: 1, Scope: scope, ResetRequired: true, Events: []api.ProjectWorkbenchEvent{}}
}

func ValidSnapshot(snapshot api.ProjectWorkbenchSnapshot, scope api.ProjectWorkbenchScope) bool {
	return snapshot.SchemaVersion == 1 && scope.Key != "" && snapshot.Scope == scope && ValidThreads(snapshot.Threads, scope)
}

func ValidThreads(threads []api.Thread, scope api.ProjectWorkbenchScope) bool {
	for _, thread := range threads {
		if thread.WorkspaceID != scope.WorkspaceID || thread.ProjectID != scope.ProjectID || thread.ParentConversationID != scope.ParentConversationID {
			return false
		}
	}
	return true
}

func EventPage(latest api.ProjectWorkbenchSnapshot, after uint64, page api.ProjectWorkbenchEvents) api.ProjectWorkbenchEvents {
	if page.ResetRequired || page.SchemaVersion != 1 || page.Scope != latest.Scope || page.Watermark != latest.Watermark {
		return Reset(latest.Scope)
	}
	if !continuous(page, after) {
		return Reset(latest.Scope)
	}
	page.Snapshot = nil
	if page.NextCursor == latest.Watermark {
		page.Snapshot = &latest
	}
	return page
}

func continuous(page api.ProjectWorkbenchEvents, after uint64) bool {
	cursor := after
	for _, event := range page.Events {
		if cursor >= page.Watermark || event.SchemaVersion != 1 || event.ScopeKey != page.Scope.Key || event.ProjectSequence != cursor+1 {
			return false
		}
		cursor++
		if !validEventSnapshot(event.Snapshot, cursor, page.Scope) {
			return false
		}
	}
	return page.NextCursor == cursor && cursor <= page.Watermark && (cursor > after || cursor == page.Watermark)
}

func validEventSnapshot(s *api.ProjectWorkbenchSnapshot, cursor uint64, scope api.ProjectWorkbenchScope) bool {
	return s == nil || (s.Watermark == cursor && ValidSnapshot(*s, scope))
}
