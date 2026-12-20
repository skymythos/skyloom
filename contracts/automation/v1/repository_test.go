package automation

import (
	"reflect"
	"strings"
	"testing"
)

func TestMultipleRepositoriesRequireEveryFrozenTarget(t *testing.T) {
	def := Definition{Repositories: []Repository{{URL: "https://github.com/owner/a", BaseBranch: "release/v1"}, {URL: "https://github.com/owner/b", BaseBranch: "develop"}}}
	request := ExecuteRequest{Revision: Revision{Definition: def}, Targets: []WorkTarget{{URL: def.Repositories[0].URL, RepositoryID: "1", Branch: "release/v1", SHA: strings.Repeat("a", 40)}, {URL: def.Repositories[1].URL, RepositoryID: "2", Branch: "develop", SHA: strings.Repeat("b", 40)}}}
	if err := ValidateWorkTargets(request); err != nil {
		t.Fatal(err)
	}
	request.Targets = request.Targets[:1]
	if err := ValidateWorkTargets(request); err == nil {
		t.Fatal("missing second target accepted")
	}
	request.Targets = append(request.Targets, request.Targets[0])
	if err := ValidateWorkTargets(request); err == nil {
		t.Fatal("foreign target accepted")
	}
	def.Repositories = append(def.Repositories, def.Repositories[0])
	if err := ValidateRepositories(def); err == nil {
		t.Fatal("duplicate repository branch accepted")
	}
	def.Repositories[2].BaseBranch = "another"
	if err := ValidateRepositories(def); err != nil {
		t.Fatal("same repository on different branches rejected", err)
	}

}

func TestRepositoryBranchesRejectUnsafeRefs(t *testing.T) {
	for _, branch := range []string{"--evil", "main\nother", "main\tother", "a..b", "a@{b", "a//b", ".hidden", "a.lock", "a/", "a.", "a[b", "a\\b"} {
		if err := ValidateRepositories(Definition{Repositories: []Repository{{URL: "https://github.com/o/r", BaseBranch: branch}}}); err == nil {
			t.Fatal(branch)
		}
	}
}

func TestRepositoryTargetContractRejectsForeignAndUnsafeTargets(t *testing.T) {
	for _, raw := range []string{"http://github.com/a/b", "https://github.com.evil/a/b", "https://token@github.com/a/b", "https://github.com/a/b?token=hidden", "https://github.com/a/b/extra"} {
		if _, err := RepositoryName(raw); err == nil {
			t.Fatal(raw)
		}
	}
	repo := Repository{URL: "https://github.com/owner/repo.git"}
	valid := WorkTarget{RepositoryID: "42", URL: "https://github.com/owner/repo", Branch: "feature", SHA: strings.Repeat("a", 40)}
	request := ExecuteRequest{Revision: Revision{Definition: Definition{Repositories: []Repository{repo}}}, Targets: []WorkTarget{valid}}
	if err := ValidateWorkTargets(request); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*WorkTarget){func(t *WorkTarget) { t.URL = "https://github.com/other/repo" }, func(t *WorkTarget) { t.SHA = "--upload-pack=evil" }, func(t *WorkTarget) { t.RepositoryID = "0" }, func(t *WorkTarget) { t.Branch = "main\nother" }} {
		target := valid
		change(&target)
		request.Targets = []WorkTarget{target}
		if err := ValidateWorkTargets(request); err == nil {
			t.Fatal(target)
		}
	}
	if err := ValidateWorkTargets(ExecuteRequest{}); err != nil {
		t.Fatal("unbound request rejected", err)
	}
	request.Targets = nil
	if err := ValidateWorkTargets(request); err == nil {
		t.Fatal("bound repository lost target")
	}
}

func TestAutomationContractsDisallowLegacySingleRepoFields(t *testing.T) {
	forbidden := map[string]bool{"repository": true, "target": true}
	for _, typ := range []reflect.Type{reflect.TypeFor[Definition](), reflect.TypeFor[ExecuteRequest]()} {
		for field := range typ.Fields() {
			tag, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if forbidden[tag] {
				t.Fatalf("%s reintroduced legacy single-repo json field %q", typ.Name(), tag)
			}
		}
	}
}
