package versioned

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

type testSpec struct{ Values []string }

func TestEngineLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 30, 0, 0, time.FixedZone("CST", 8*60*60))
	engine := Engine[testSpec]{
		Clone: func(spec testSpec) testSpec { return testSpec{Values: append([]string(nil), spec.Values...)} },
		Digest: func(spec testSpec) (string, error) {
			digest := sha256.Sum256([]byte(spec.Values[0]))
			return hex.EncodeToString(digest[:]), nil
		},
		Now: func() time.Time { return now },
	}

	state, violation := engine.SaveDraft(State[testSpec]{}, SaveDraftRequest[testSpec]{ExpectedRevision: 0, BaseVersion: " 0.9.0 ", SuggestedVersion: "1.0.0", Spec: testSpec{Values: []string{"v1"}}})
	if violation != ViolationNone || state.Draft == nil || state.Draft.Revision != 1 {
		t.Fatalf("save draft = %#v, violation %v", state, violation)
	}
	if state.Draft.BaseVersion != "0.9.0" || state.Draft.SuggestedVersion != "1.0.0" || state.Draft.UpdatedAt != "2026-08-19T01:30:00Z" {
		t.Fatalf("normalized draft = %#v", state.Draft)
	}

	published, violation, err := engine.Publish(state, PublishRequest{ExpectedRevision: 1, ExpectedTagRevision: 0, Version: "1.0.0", Notes: " stable ", UpdateLatest: true})
	if err != nil || violation != ViolationNone {
		t.Fatalf("publish violation %v: %v", violation, err)
	}
	if published.Draft != nil || len(published.Releases) != 1 || published.Tags["latest"] != "1.0.0" || published.TagRevision != 1 {
		t.Fatalf("published state = %#v", published)
	}
	if published.Releases[0].Notes != "stable" || published.Releases[0].PublishedAt != "2026-08-19T01:30:00Z" {
		t.Fatalf("published release = %#v", published.Releases[0])
	}

	moved, violation := engine.MoveTag(published, MoveTagRequest{Tag: "stable", Version: "1.0.0", ExpectedTagRevision: 1})
	if violation != ViolationNone || moved.Tags["stable"] != "1.0.0" || moved.TagRevision != 2 {
		t.Fatalf("move tag = %#v, violation %v", moved, violation)
	}
}

func TestEngineConflictsAndImmutability(t *testing.T) {
	engine := Engine[testSpec]{Clone: func(spec testSpec) testSpec { return testSpec{Values: append([]string(nil), spec.Values...)} }, Digest: func(testSpec) (string, error) { return "digest", nil }}
	original := State[testSpec]{
		Draft:       &Draft[testSpec]{Spec: testSpec{Values: []string{"draft"}}, Revision: 2},
		Releases:    []Release[testSpec]{{Spec: testSpec{Values: []string{"release"}}, Version: "1.0.0"}},
		Tags:        map[string]string{"latest": "1.0.0"},
		TagRevision: 1,
	}

	if _, violation := engine.SaveDraft(original, SaveDraftRequest[testSpec]{ExpectedRevision: 1, Spec: testSpec{}}); violation != ViolationRevisionConflict {
		t.Fatalf("save violation = %v", violation)
	}
	if _, violation, _ := engine.Publish(original, PublishRequest{ExpectedRevision: 2, Version: "1.0.0", Notes: "duplicate"}); violation != ViolationVersionExists {
		t.Fatalf("publish violation = %v", violation)
	}
	if _, violation := engine.MoveTag(original, MoveTagRequest{Tag: "stable", Version: "2.0.0", ExpectedTagRevision: 1}); violation != ViolationNotFound {
		t.Fatalf("move tag violation = %v", violation)
	}

	updated, violation := engine.SaveDraft(original, SaveDraftRequest[testSpec]{ExpectedRevision: 2, Spec: testSpec{Values: []string{"new"}}})
	if violation != ViolationNone {
		t.Fatalf("save violation = %v", violation)
	}
	updated.Tags["latest"] = "changed"
	updated.Releases[0].Spec.Values[0] = "changed"
	if original.Tags["latest"] != "1.0.0" || original.Releases[0].Spec.Values[0] != "release" {
		t.Fatalf("input state mutated: %#v", original)
	}
}

func TestDiscardDraftSignalsDefinitionDeletion(t *testing.T) {
	engine := Engine[string]{}
	state := State[string]{Draft: &Draft[string]{Revision: 1}, Tags: map[string]string{}}
	_, deleteDefinition, violation := engine.DiscardDraft(state, 1)
	if violation != ViolationNone || !deleteDefinition {
		t.Fatalf("discard = delete %v, violation %v", deleteDefinition, violation)
	}
	state.Releases = []Release[string]{{Version: "1.0.0"}}
	updated, deleteDefinition, violation := engine.DiscardDraft(state, 1)
	if violation != ViolationNone || deleteDefinition || updated.Draft != nil {
		t.Fatalf("discard released definition = %#v, delete %v, violation %v", updated, deleteDefinition, violation)
	}
}

func TestValidSemVer(t *testing.T) {
	for _, value := range []string{"1.0.0", "1.2.3-rc.1+build.4"} {
		if !ValidSemVer(value) {
			t.Fatalf("expected valid semver %q", value)
		}
	}
	for _, value := range []string{"v1.0.0", "01.0.0", "1.0", " 1.0.0 "} {
		if ValidSemVer(value) {
			t.Fatalf("expected invalid semver %q", value)
		}
	}
}
