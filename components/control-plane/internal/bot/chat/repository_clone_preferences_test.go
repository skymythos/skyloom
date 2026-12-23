package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

type cloneProfilesFixture struct {
	minutes map[string]int
	err     error
}

func (p *cloneProfilesFixture) GetAccountProfile(_ context.Context, principal iam.Principal) (iam.AccountProfile, error) {
	return iam.AccountProfile{GitCloneTimeoutMinutes: p.minutes[principal.SubjectID]}, p.err
}

func TestCloneBudgetPersonalFallbackAndFrozen(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "20m")
	profiles := &cloneProfilesFixture{minutes: map[string]int{"a": 45}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{CloneProfiles: profiles})
	for _, tc := range []struct {
		user, frozen string
		want         time.Duration
	}{{"a", "", 45 * time.Minute}, {"b", "", 20 * time.Minute}, {"a", "30m", 30 * time.Minute}} {
		got, err := app.ResolveCloneBudgetForTest(t.Context(), iam.Principal{SubjectID: tc.user}, tc.frozen)
		if err != nil || got.Total != tc.want {
			t.Fatalf("%+v: %v %v", tc, got, err)
		}
	}
	profiles.err = errors.New("unavailable")
	if _, err := app.ResolveCloneBudgetForTest(t.Context(), iam.Principal{SubjectID: "a"}, ""); err == nil {
		t.Fatal("profile error suppressed")
	}
}

func TestProjectCloneQueueFreezesPersonalBudget(t *testing.T) {
	queue := &memoryCloneJobs{}
	authority := &retryInputProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}
	profiles := &cloneProfilesFixture{minutes: map[string]int{"user-a": 45}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: authority}), RepositoryCloneJobs: queue, CloneProfiles: profiles})
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: workspace.RepositoryCloneRequest{WorkspaceID: "workspace-a", ProjectID: "project-a", URL: "https://github.com/example/repo.git"}, RequestID: "one"}
	first, err := app.StartProjectRepositoryClone(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	profiles.minutes["user-a"] = 90
	retry, err := app.StartProjectRepositoryClone(t.Context(), principal, request)
	if err != nil || retry.ID != first.ID || len(queue.jobs) != 1 || queue.jobs[0].BudgetTotal != "45m0s" {
		t.Fatalf("retry=%+v jobs=%+v err=%v", retry, queue.jobs, err)
	}
}
