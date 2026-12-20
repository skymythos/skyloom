package groupchat

import (
	"reflect"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestSnapshotCoverageSurvivesCompactionAndAffectsDigest(t *testing.T) {
	snapshot := gc.Snapshot{}
	for i := range 70 {
		event := gc.Event{MessageID: "message", Revision: 1, Seq: int64(i + 1), Text: "讨论", Source: "console"}
		if i == 0 {
			event.Source, event.GroupCoverage = "im", "mentions_only"
		}
		if i == 1 {
			event.Source, event.GroupCoverage = "im", "subscribed_messages"
		}
		if i == 2 {
			event.Source = "im"
		}
		snapshot.Messages = append(snapshot.Messages, event)
	}
	if err := compactSnapshot(&snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Messages) != 64 || !reflect.DeepEqual(snapshot.CoverageGaps, []string{"mentions_only", "subscribed_messages", "unknown"}) {
		t.Fatal("historical reception limits lost", snapshot.CoverageGaps)
	}
	digest := gc.SnapshotDigest(snapshot)
	snapshot.CoverageGaps = nil
	if gc.SnapshotDigest(snapshot) == digest {
		t.Fatal("coverage changed without changing frozen snapshot identity")
	}
}

func TestCollectionPersistsCoverageForEveryNewProvider(t *testing.T) {
	for _, provider := range []string{"slack", "wecom", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			service, _, principal, _ := serviceFixture(t)
			request := collectionRequest()
			request.Channel.Provider, request.Author.Provider = provider, provider
			request.GroupCoverage = "mentions_only"
			if _, err := service.Collect(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			group, err := service.EnsureVerifiedChannel(t.Context(), principal, request.Channel, "workspace-a")
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := service.Context(t.Context(), principal, ReadRequest{GroupChatID: group.ID, TopicID: group.TopicID})
			if err != nil || len(snapshot.Messages) != 1 || snapshot.Messages[0].GroupCoverage != request.GroupCoverage || !reflect.DeepEqual(snapshot.CoverageGaps, []string{"mentions_only"}) {
				t.Fatal("coverage missing from persisted snapshot", snapshot, err)
			}
		})
	}
}
