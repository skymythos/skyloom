package application

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	conversation "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestEnvironmentNotificationRefreshesHealthyProbeTime(t *testing.T) {
	t.Parallel()
	sink := &stateSinkFixture{}
	checked := time.Date(2026, 10, 28, 15, 0, 0, 0, time.UTC)
	value := development.Environment{ID: "e", OwnerID: "u", Ready: true, ManagedServices: []development.ManagedService{{ID: "workspace-api", Health: development.ManagedServiceHealth{State: "healthy", CheckedAt: &checked}}}}
	if err := observeEnvironment(t.Context(), sink, value); err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(sink.values)
	checked = checked.Add(30 * time.Second)
	if err := observeEnvironment(t.Context(), sink, value); err != nil || maps.Equal(before, sink.values) {
		t.Fatal("healthy probe timestamp was not delivered; the chat will expire its cached health")
	}
	before = maps.Clone(sink.values)
	if err := observeEnvironment(t.Context(), sink, value); err != nil || !maps.Equal(before, sink.values) {
		t.Fatal("identical health observation changed the notification digest")
	}
}

type stateSinkFixture struct {
	values map[string]string
	modes  map[string]string
	err    error
	onMode func()
}

func (s *stateSinkFixture) Observe(_ context.Context, scope notification.Scope, topic, digest string) error {
	if s.err != nil {
		return s.err
	}
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[scope.UserID+":"+scope.WorkspaceID+":"+topic] = digest
	return nil
}

func (s *stateSinkFixture) SetScopeModes(_ notification.Scope, modes map[string]string) error {
	s.modes = maps.Clone(modes)
	if s.onMode != nil {
		s.onMode()
	}
	return nil
}

type stateIdentityFixture struct{ err error }

func (f stateIdentityFixture) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return iam.Principal{SubjectID: "u", WorkspaceIDs: []string{"w"}}, f.err
}

type stateEnvironmentFixture struct{ err error }

func (f stateEnvironmentFixture) List(context.Context, iam.Principal) ([]development.Environment, error) {
	return []development.Environment{{ID: "e", OwnerID: "u", Ready: true}}, f.err
}

func (stateEnvironmentFixture) SetStateObserver(func(context.Context, development.Environment) error) error {
	return nil
}

type stateLocalFixture struct {
	call func(*conversation.StateChangeSnapshot) (conversation.StateChangeSnapshot, error)
}

func (f stateLocalFixture) WatchLocalStateChanges(_ context.Context, _, _ string, after *conversation.StateChangeSnapshot) (conversation.StateChangeSnapshot, error) {
	return f.call(after)
}

func localStateFixture() conversation.StateChangeSnapshot {
	versions := make([]conversation.StateChangeVersion, 0, len(localStateTopics))
	for _, topic := range localStateTopics {
		versions = append(versions, conversation.StateChangeVersion{Topic: topic, Version: 7})
	}
	return conversation.StateChangeSnapshot{SourceEpoch: "source", RuntimeGeneration: 2, WorkspaceID: "w", Versions: versions}
}

// 基线全部持久接收后才能宣布通知模式；没有后续写入的新代次同样推进摘要。
func TestConsoleStateLocalBaselineAndGenerationTakeover(t *testing.T) {
	t.Parallel()
	scope := notification.Scope{UserID: "u", WorkspaceID: "w"}
	sink := &stateSinkFixture{}
	first := localStateFixture()
	if err := observeLocalState(t.Context(), sink, scope, first); err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(sink.values)
	first.RuntimeGeneration++
	if err := observeLocalState(t.Context(), sink, scope, first); err != nil {
		t.Fatal(err)
	}
	for key, previous := range before {
		if sink.values[key] == previous {
			t.Fatalf("new generation not invalidated: %s", key)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sink.onMode = cancel
	sources := consoleStateSources{identities: stateIdentityFixture{}, environment: stateEnvironmentFixture{}, local: stateLocalFixture{call: func(after *conversation.StateChangeSnapshot) (conversation.StateChangeSnapshot, error) {
		if after != nil {
			t.Fatal("first read skipped baseline")
		}
		return first, nil
	}}}
	sources.followChanges(ctx, scope, sink)
	for _, topic := range append(localStateTopics, "environment.personal") {
		if sink.modes[topic] != "notification" {
			t.Fatalf("baseline not enabled: %v", sink.modes)
		}
	}
}

func TestConsoleStateIncompleteSourceDoesNotDisableRecovery(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"source", "projection"} {
		t.Run(failure, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sink := &stateSinkFixture{onMode: cancel}
			if failure == "projection" {
				sink.err = errors.New("storage unavailable")
			}
			sources := consoleStateSources{local: stateLocalFixture{call: func(*conversation.StateChangeSnapshot) (conversation.StateChangeSnapshot, error) {
				if failure == "source" {
					return conversation.StateChangeSnapshot{}, errors.New("source unavailable")
				}
				return localStateFixture(), nil
			}}}
			sources.followChanges(ctx, notification.Scope{UserID: "u", WorkspaceID: "w"}, sink)
			for _, topic := range localStateTopics {
				if sink.modes[topic] != "legacy" {
					t.Fatalf("incomplete source enabled: %v", sink.modes)
				}
			}
		})
	}
}

func TestConsoleStateEnvironmentBaselineFailuresAndHeartbeatDigest(t *testing.T) {
	t.Parallel()
	scope := notification.Scope{UserID: "u", WorkspaceID: "w"}
	for _, sources := range []consoleStateSources{
		{},
		{identities: stateIdentityFixture{err: errors.New("revoked")}, environment: stateEnvironmentFixture{}},
		{identities: stateIdentityFixture{}, environment: stateEnvironmentFixture{err: errors.New("unavailable")}},
	} {
		if mode := sources.environmentBaseline(t.Context(), scope, &stateSinkFixture{})["environment.personal"]; mode != "legacy" {
			t.Fatal("unknown environment enabled notifications")
		}
	}
	sink := &stateSinkFixture{}
	value := development.Environment{ID: "e", OwnerID: "u", Ready: true}
	if err := observeEnvironment(t.Context(), sink, value); err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(sink.values)
	if err := observeEnvironment(t.Context(), sink, value); err != nil || !maps.Equal(before, sink.values) {
		t.Fatal("unchanged state digest drifted")
	}
	value.Ready = false
	if err := observeEnvironment(t.Context(), sink, value); err != nil || maps.Equal(before, sink.values) {
		t.Fatal("readiness loss not recorded")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if waitStateRetry(ctx) {
		t.Fatal("canceled source retry continued")
	}
}
