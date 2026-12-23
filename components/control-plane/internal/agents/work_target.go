package agentsservice

import (
	"context"
	"encoding/json"
	"fmt"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

var githubTargetURL = regexp.MustCompile(`https://github\.com/[^/\s<>"\x60]+/[^/\s<>"\x60]+/(pull|issues)/[0-9]+`)

// prepareWorkTarget 在排队时解析当前基线，取得 Sandbox 后不再悄悄更换目标。
func (s *Service) prepareWorkTarget(ctx context.Context, run *automation.Run, def automation.Definition) error {
	if len(run.Targets) > 0 {
		return nil
	}
	resources := []string{}
	if def.State != nil {
		resources = append(resources, "state:"+run.WorkspaceID+":"+run.DefinitionID)
	}
	targets, err := s.resolveWorkTargets(ctx, *run, def)
	if err != nil {
		return err
	}
	run.Targets = targets
	for _, target := range targets {
		resources = append(resources, target.Resources...)
	}
	slices.Sort(resources)
	resources = slices.Compact(resources)
	if slices.Equal(resources, run.Resources) && len(targets) == 0 {
		return nil
	}
	run.Resources = resources
	return s.Store.UpdateRun(ctx, *run, "queued", runGeneration(*run))
}

func (s *Service) repositoryToken(ctx context.Context, run automation.Run, repository, connectorID string) (string, error) {
	p, err := s.writablePrincipal(ctx, run.RunAs, run.WorkspaceID)
	if err != nil {
		return "", err
	}
	if s.GitCredentials == nil {
		return "", ErrForbidden
	}
	credentials, err := s.GitCredentials(ctx, p)
	if err != nil {
		return "", err
	}
	for _, c := range credentials {
		if connectorID != "" && !strings.HasPrefix(c.Identity, connectorID+":") {
			continue
		}
		scope := strings.TrimSuffix(c.ScopeURL, "/")
		if c.Token != "" && (scope == "https://github.com" || strings.EqualFold(strings.TrimSuffix(scope, ".git"), "https://github.com/"+repository)) {
			return c.Token, nil
		}
	}
	return "", fmt.Errorf("%w: GitHub authorization required", ErrForbidden)
}

type githubRepository struct {
	ID            int64  `json:"id"`
	DefaultBranch string `json:"default_branch"`
}
type githubBranch struct {
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}
type githubPull struct {
	State string `json:"state"`
	Head  struct {
		Ref  string           `json:"ref"`
		SHA  string           `json:"sha"`
		Repo githubRepository `json:"repo"`
	} `json:"head"`
}

func (s *Service) githubRead(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	client := s.gitHubHTTP
	if client == nil {
		client = safehttp.NewWithHeaderTimeout(15*time.Second, 15*time.Second, true)
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub target lookup: HTTP %d", response.StatusCode)
	}
	return json.NewDecoder(http.MaxBytesReader(nil, response.Body, 2<<20)).Decode(out)
}

func (s *Service) resolveWorkTarget(ctx context.Context, run automation.Run, repository automation.Repository) (automation.WorkTarget, error) {
	name, err := automation.RepositoryName(repository.URL)
	if err != nil {
		return automation.WorkTarget{}, err
	}
	token, err := s.repositoryToken(ctx, run, name, repository.ConnectorID)
	if err != nil {
		return automation.WorkTarget{}, err
	}
	var repo githubRepository
	if err = s.githubRead(ctx, token, "/repos/"+name, &repo); err != nil {
		return automation.WorkTarget{}, err
	}
	branch := repository.BaseBranch
	if branch == "" {
		branch = repo.DefaultBranch
	}
	target := automation.WorkTarget{URL: "https://github.com/" + name, RepositoryID: strconv.FormatInt(repo.ID, 10), Branch: branch}
	raw, _ := run.Inputs["target"].(string)
	if raw == "" {
		raw, _ = run.Inputs["request"].(string)
		raw = githubTargetURL.FindString(raw)
	}
	if raw != "" {
		if err = s.resolveGitHubObject(ctx, token, name, repo.ID, raw, &target); err != nil {
			return target, err
		}
	}
	return s.finishWorkTarget(ctx, token, name, repository, target)
}

func (s *Service) finishWorkTarget(ctx context.Context, token, name string, repository automation.Repository, target automation.WorkTarget) (automation.WorkTarget, error) {
	if target.SHA == "" {
		var ref githubBranch
		if err := s.githubRead(ctx, token, "/repos/"+name+"/branches/"+url.PathEscape(target.Branch), &ref); err != nil {
			return target, err
		}
		target.SHA = ref.Commit.SHA
	}
	if target.RepositoryID == "0" || target.SHA == "" {
		return target, ErrInvalid
	}
	if repository.Write {
		root := "github:" + target.RepositoryID
		target.Resources = []string{root + "/branch/" + target.Branch}
		if target.PullRequest > 0 {
			target.Resources = append(target.Resources, root+"/pr/"+strconv.Itoa(target.PullRequest))
		} else {
			target.Resources = []string{root + "/*"}
		}
	}
	return target, nil
}

func (s *Service) resolveGitHubObject(ctx context.Context, token, name string, repoID int64, raw string, target *automation.WorkTarget) error {
	u, err := url.Parse(strings.TrimRight(raw, ".,)"))
	if err != nil || u.Host != "github.com" || u.Scheme != "https" {
		return ErrInvalid
	}
	path := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(path) != 4 || !strings.EqualFold(strings.Join(path[:2], "/"), name) {
		return fmt.Errorf("%w: target must belong to the configured repository", ErrInvalid)
	}
	number, err := strconv.Atoi(path[3])
	if err != nil || number <= 0 {
		return ErrInvalid
	}
	return s.readGitHubObject(ctx, token, name, repoID, path[2], number, target)
}
func (s *Service) readGitHubObject(ctx context.Context, token, name string, repoID int64, kind string, number int, target *automation.WorkTarget) error {
	var err error
	switch kind {
	case "pull":
		var pr githubPull
		if err = s.githubRead(ctx, token, "/repos/"+name+"/pulls/"+strconv.Itoa(number), &pr); err != nil {
			return err
		}
		if pr.State != "open" || pr.Head.Repo.ID != repoID {
			return fmt.Errorf("%w: target must be an open PR in the configured repository", ErrInvalid)
		}
		target.PullRequest, target.Branch, target.SHA = number, pr.Head.Ref, pr.Head.SHA
	case "issues":
		var issue struct {
			State string `json:"state"`
		}
		if err = s.githubRead(ctx, token, "/repos/"+name+"/issues/"+strconv.Itoa(number), &issue); err != nil {
			return err
		}
		if issue.State != "open" {
			return fmt.Errorf("%w: issue is closed", ErrInvalid)
		}
		target.Issue = number
	default:
		return ErrInvalid
	}
	return nil
}

// resolveWorkTargets 仅向目标所属仓库应用 PR/Issue，其余仓库使用各自配置的基线。
func (s *Service) resolveWorkTargets(ctx context.Context, run automation.Run, def automation.Definition) ([]automation.WorkTarget, error) {
	repositories := def.Repositories
	if len(repositories) == 0 {
		return nil, nil
	}
	raw, _ := run.Inputs["target"].(string)
	if raw == "" {
		request, _ := run.Inputs["request"].(string)
		raw = githubTargetURL.FindString(request)
	}
	owner, err := targetRepositoryIndex(raw, repositories)
	if err != nil {
		return nil, err
	}
	targets := make([]automation.WorkTarget, 0, len(repositories))
	for i, repository := range repositories {
		current := run
		current.Inputs = maps.Clone(run.Inputs)
		if i != owner {
			delete(current.Inputs, "target")
			delete(current.Inputs, "request")
		}
		target, err := s.resolveWorkTarget(ctx, current, repository)
		if err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func targetRepositoryIndex(raw string, repositories []automation.Repository) (int, error) {
	if raw == "" {
		return -1, nil
	}
	u, err := url.Parse(strings.TrimRight(raw, ".,)"))
	if err != nil {
		return -1, ErrInvalid
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 {
		return -1, ErrInvalid
	}
	for i, repository := range repositories {
		name, err := automation.RepositoryName(repository.URL)
		if err != nil {
			return -1, err
		}
		if strings.EqualFold(name, strings.Join(parts[:2], "/")) {
			return i, nil
		}
	}
	return -1, fmt.Errorf("%w: target must belong to a configured repository", ErrInvalid)
}

// workTargetsChanged 在派发前复核所有仓库；任一分支移动都停止本次执行。
func (s *Service) workTargetsChanged(ctx context.Context, run automation.Run, def automation.Definition) (bool, error) {
	previous := run.Targets
	if len(previous) == 0 {
		return false, nil
	}
	latest, err := s.resolveWorkTargets(ctx, run, def)
	if err != nil {
		return false, err
	}
	if len(latest) != len(previous) {
		return true, nil
	}
	for i, target := range latest {
		if target.SHA != previous[i].SHA || target.Branch != previous[i].Branch || target.RepositoryID != previous[i].RepositoryID {
			return true, nil
		}
	}
	return false, nil
}
