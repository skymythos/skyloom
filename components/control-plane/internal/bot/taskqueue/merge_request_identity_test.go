package taskqueue

import "testing"

func TestMergeRequestIdentityProviderCase(t *testing.T) {
	for _, tc := range []struct {
		provider string
		equal    bool
	}{{"github", true}, {"gitlab", false}} {
		a := MergeRequestSource{Provider: tc.provider, Repository: "https://git.example/Team/Repo.git", Number: 1}
		b := MergeRequestSource{Provider: tc.provider, Repository: "https://GIT.example/team/repo", Number: 1}
		if got := mergeRequestIdentity(a) == mergeRequestIdentity(b); got != tc.equal {
			t.Errorf("%s equal=%v", tc.provider, got)
		}
	}
}
