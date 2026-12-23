package development

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	projectide "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/ide/project"
)

type threadQuiesceFixture struct {
	events *[]string
	err    error
}

func (f threadQuiesceFixture) QuiesceWorkspace(_ context.Context, workspace, root string, discard bool) (func(), error) {
	*f.events = append(*f.events, "ide:"+workspace+":"+root)
	if f.err != nil {
		return nil, f.err
	}
	return func() { *f.events = append(*f.events, "release-ide") }, nil
}

func (f threadQuiesceFixture) QuiesceConversation(_ context.Context, workspace, conversation string) (func(), error) {
	*f.events = append(*f.events, "native:"+workspace+":"+conversation)
	if f.err != nil {
		return nil, f.err
	}
	return func() { *f.events = append(*f.events, "release-native") }, nil
}

func TestThreadWorkspaceQuiesceKeepsBothGatesUntilCleanupFinishes(t *testing.T) {
	t.Parallel()
	var events []string
	quiesce := threadWorkspaceQuiesce(threadQuiesceFixture{events: &events}, threadQuiesceFixture{events: &events})
	release, err := quiesce(t.Context(), "workspace", "/workspace/threads/workspace/project/thread-one", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatal(events)
	}
	release()
	want := []string{"ide:workspace:/workspace/threads/workspace/project/thread-one", "native:workspace:thread-one", "release-native", "release-ide"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events=%v", events)
	}
}

func TestThreadWorkspaceQuiesceClassifiesOnlyNoSideEffectIDERejections(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{projectide.ErrWorkspaceBusy, projectide.ErrWorkspaceDirty, errors.New("unproven stop")} {
		var events []string
		quiesce := threadWorkspaceQuiesce(threadQuiesceFixture{events: &events, err: failure}, threadQuiesceFixture{events: &events})
		_, err := quiesce(t.Context(), "workspace", "/workspace/threads/workspace/project/thread-one", false)
		if !errors.Is(err, failure) || len(events) != 1 {
			t.Fatalf("failure=%v events=%v err=%v", failure, events, err)
		}
		wantConflict := errors.Is(failure, projectide.ErrWorkspaceBusy) || errors.Is(failure, projectide.ErrWorkspaceDirty)
		if errors.Is(err, agentconversation.ErrConflict) != wantConflict {
			t.Fatal("unproven writer treated as a safe preflight rejection")
		}
	}
}

func TestThreadWorkspaceQuiesceReleasesIDEIfNativeCannotStop(t *testing.T) {
	t.Parallel()
	var events []string
	failure := errors.New("unproven native stop")
	quiesce := threadWorkspaceQuiesce(threadQuiesceFixture{events: &events}, threadQuiesceFixture{events: &events, err: failure})
	_, err := quiesce(t.Context(), "workspace", "/workspace/threads/workspace/project/thread-one", false)
	if !errors.Is(err, failure) || !reflect.DeepEqual(events, []string{"ide:workspace:/workspace/threads/workspace/project/thread-one", "native:workspace:thread-one", "release-ide"}) {
		t.Fatalf("events=%v err=%v", events, err)
	}
}
