package agentconversationv1

import (
	"strings"
	"testing"
)

func TestRepositoryDirectoryName(t *testing.T) {
	for _, name := range []string{"MyRepo", ".github", "_Repo", "-Repo", "a.b-c_d", strings.Repeat("N", 128), ".Git", ".Fusion"} {
		if !ValidRepositoryDirectoryName(name) {
			t.Errorf("valid name rejected: %q", name)
		}
	}
	for _, name := range []string{"", ".", "..", ".git", ".fusion", "repo/name", `repo\name`, " repo", "repo ", "repo\tname", "repo\nname", "repo\x00name", "repo\x7fname", "仓库", strings.Repeat("N", 129)} {
		if ValidRepositoryDirectoryName(name) {
			t.Errorf("unsafe name accepted: %q", name)
		}
	}
}

func TestRepositoryPath(t *testing.T) {
	for _, relative := range []string{"MyRepo", "nested/MyRepo", "repo-1111111111111111/.github", "repo-1111111111111111/-Repo", "_parent/_Repo"} {
		if !ValidRepositoryPath(relative) {
			t.Errorf("valid path rejected: %q", relative)
		}
	}
	for _, relative := range []string{"", "/repo", "repo/", "repo//name", "repo/../name", "repo/.git", ".fusion/repo", "nested/repo name", "repo\x00name"} {
		if ValidRepositoryPath(relative) {
			t.Errorf("unsafe path accepted: %q", relative)
		}
	}
}

func TestValidLocalDirectoryBinding(t *testing.T) {
	for _, binding := range []LocalDirectoryBinding{
		{ID: "d1", Path: "/Users/alice/Github/app", Label: "app", Branch: "main"},
		{Path: "~/Github/app"},
		{Path: `C:\Users\alice\repo`},
	} {
		if !ValidLocalDirectoryBinding(binding) {
			t.Errorf("valid local directory rejected: %+v", binding)
		}
	}
	for _, binding := range []LocalDirectoryBinding{
		{Path: ""},
		{Path: "relative/path"},
		{Path: "/Users/alice/../etc"},
		{Path: " /Users/alice/app"},
		{Path: "/Users/alice/app\n"},
		{ID: "bad\nid", Path: "/Users/alice/app"},
	} {
		if ValidLocalDirectoryBinding(binding) {
			t.Errorf("unsafe local directory accepted: %+v", binding)
		}
	}
}
