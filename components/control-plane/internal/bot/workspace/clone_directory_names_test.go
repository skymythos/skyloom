package conversationworkspace

import (
	"errors"
	"strings"
	"testing"
)

func TestRepositoryCloneDirectoryAcceptsGitBasenameAndSafeAliases(t *testing.T) {
	for _, tc := range []struct{ remote, directory, want string }{
		{"https://git.example/Owner/MyRepo.git", "", "MyRepo"},
		{"https://git.example/Owner/.github.git", "", ".github"},
		{"https://git.example/Owner/MyRepo.git", "-Repo", "-Repo"},
		{"https://git.example/Owner/MyRepo.git", "_Repo", "_Repo"},
		{"https://git.example/Owner/Remote%20Repo.git", "Alias", "Alias"},
		{"https://git.example/Owner/MyRepo.git", "repo-1111111111111111/.github", "repo-1111111111111111/.github"},
	} {
		got, err := RepositoryCloneDirectory(RepositoryCloneRequest{URL: tc.remote, Directory: tc.directory})
		if err != nil || got != tc.want {
			t.Errorf("directory=%q want=%q err=%v", got, tc.want, err)
		}
	}
	for _, leaf := range []string{".", "..", ".git", ".fusion", " repo", "repo ", "repo name", "repo\tname", "repo\x00name", `repo\name`, strings.Repeat("N", 129)} {
		for _, directory := range []string{leaf, "repo-1111111111111111/" + leaf} {
			if _, err := RepositoryCloneDirectory(RepositoryCloneRequest{URL: "https://git.example/Owner/MyRepo.git", Directory: directory}); !errors.Is(err, ErrInvalid) {
				t.Errorf("unsafe directory=%q err=%v", directory, err)
			}
		}
	}
}
