package connevent

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// githubPayload 是归一化实际用到的 GitHub payload 子集。GitHub 会持续新增字段和
// 事件，所以解码不拒绝未知字段；未单独处理的事件只写入 repository、sender、action。
type githubPayload struct {
	Action      string            `json:"action"`
	Repository  githubRepository  `json:"repository"`
	Sender      githubUser        `json:"sender"`
	Pusher      githubPusher      `json:"pusher"`
	Ref         string            `json:"ref"`
	Before      string            `json:"before"`
	After       string            `json:"after"`
	Compare     string            `json:"compare"`
	Commits     []githubCommit    `json:"commits"`
	HeadCommit  *githubCommit     `json:"head_commit"`
	PullRequest githubPullRequest `json:"pull_request"`
	Issue       githubIssue       `json:"issue"`
	Comment     githubComment     `json:"comment"`
	WorkflowRun githubWorkflowRun `json:"workflow_run"`
	Release     githubRelease     `json:"release"`
	Review      githubReview      `json:"review"`
	CheckRun    githubCheckRun    `json:"check_run"`
}

type githubRepository struct {
	FullName string `json:"full_name"`
}

type githubUser struct {
	Login string `json:"login"`
}

// githubPusher 是 push 事件的推送者；它的名字在 name 而不是 login。
type githubPusher struct {
	Name string `json:"name"`
}

type githubCommit struct {
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

// githubRef 是 PR 的 base/head 引用，包含分支名与提交 SHA。
type githubRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

type githubLabel struct {
	Name string `json:"name"`
}

type githubPullRequest struct {
	Number    int           `json:"number"`
	Title     string        `json:"title"`
	HTMLURL   string        `json:"html_url"`
	State     string        `json:"state"`
	Body      string        `json:"body"`
	Draft     bool          `json:"draft"`
	User      githubUser    `json:"user"`
	Base      githubRef     `json:"base"`
	Head      githubRef     `json:"head"`
	Labels    []githubLabel `json:"labels"`
	UpdatedAt string        `json:"updated_at"`
}

type githubIssue struct {
	Number    int           `json:"number"`
	Title     string        `json:"title"`
	HTMLURL   string        `json:"html_url"`
	State     string        `json:"state"`
	Body      string        `json:"body"`
	User      githubUser    `json:"user"`
	Labels    []githubLabel `json:"labels"`
	UpdatedAt string        `json:"updated_at"`
}

type githubComment struct {
	Body      string     `json:"body"`
	HTMLURL   string     `json:"html_url"`
	User      githubUser `json:"user"`
	UpdatedAt string     `json:"updated_at"`
}

type githubWorkflowRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
	Event      string `json:"event"`
	UpdatedAt  string `json:"updated_at"`
}

type githubRelease struct {
	TagName     string     `json:"tag_name"`
	Name        string     `json:"name"`
	HTMLURL     string     `json:"html_url"`
	Body        string     `json:"body"`
	Draft       bool       `json:"draft"`
	Prerelease  bool       `json:"prerelease"`
	Author      githubUser `json:"author"`
	PublishedAt string     `json:"published_at"`
	CreatedAt   string     `json:"created_at"`
}

type githubReview struct {
	State       string     `json:"state"`
	Body        string     `json:"body"`
	HTMLURL     string     `json:"html_url"`
	User        githubUser `json:"user"`
	SubmittedAt string     `json:"submitted_at"`
}

type githubCheckSuite struct {
	HeadBranch string `json:"head_branch"`
}

type githubCheckRun struct {
	Name        string           `json:"name"`
	Status      string           `json:"status"`
	Conclusion  string           `json:"conclusion"`
	HTMLURL     string           `json:"html_url"`
	HeadSHA     string           `json:"head_sha"`
	StartedAt   string           `json:"started_at"`
	CompletedAt string           `json:"completed_at"`
	CheckSuite  githubCheckSuite `json:"check_suite"`
}

// occurredAt 选择 payload 中最贴近动作发生时间的时间戳：PR/issues/评论用 updated_at，
// push 用 head_commit.timestamp，其余按事件选择。全部缺失或无法解析时回退服务器时间，
// 保证事件队列拿到的 OccurredAt 永远非零（Accept 不会补这个字段）。
func (p githubPayload) occurredAt(event string) time.Time {
	for _, value := range p.occurredAtCandidates(event) {
		if parsed, ok := parseGitHubTime(value); ok {
			return parsed
		}
	}
	return serverNow()
}

// occurredAtCandidates 返回该事件按优先级排列的候选时间戳；payload 没有时间字段时返回空。
func (p githubPayload) occurredAtCandidates(event string) []string {
	switch event {
	case "pull_request":
		return []string{p.PullRequest.UpdatedAt}
	case "issues":
		return []string{p.Issue.UpdatedAt}
	case "issue_comment":
		return []string{p.Comment.UpdatedAt}
	case "push":
		if p.HeadCommit != nil {
			return []string{p.HeadCommit.Timestamp}
		}
	case "workflow_run":
		return []string{p.WorkflowRun.UpdatedAt}
	case "release":
		return []string{p.Release.PublishedAt, p.Release.CreatedAt}
	case "pull_request_review":
		return []string{p.Review.SubmittedAt}
	case "check_run":
		return []string{p.CheckRun.CompletedAt, p.CheckRun.StartedAt}
	}
	return nil
}

// parseGitHubTime 解析 GitHub 的 RFC3339 时间戳；空值或格式异常返回 false。
func parseGitHubTime(value string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

// data 生成扁平事件字段。repository/sender/action 对所有事件可用，其余字段按
// family 裁剪；data 的键必须与 Catalog 中同一事件的 fields 名称一致。
func (p githubPayload) data(event string) map[string]any {
	data := map[string]any{}
	putString(data, "repository", p.Repository.FullName)
	putString(data, "sender", p.Sender.Login)
	putString(data, "action", p.Action)
	switch event {
	case "push":
		p.pushData(data)
	case "pull_request":
		p.pullRequestData(data)
	case "issues":
		p.issueData(data)
	case "issue_comment":
		p.issueCommentData(data)
	case "workflow_run":
		p.workflowRunData(data)
	case "release":
		p.releaseData(data)
	case "pull_request_review":
		p.reviewData(data)
	case "check_run":
		p.checkRunData(data)
	}
	return data
}

func (p githubPayload) pushData(data map[string]any) {
	putString(data, "ref", p.Ref)
	if branch, ok := strings.CutPrefix(p.Ref, "refs/heads/"); ok {
		putString(data, "branch", branch)
	}
	putString(data, "before", p.Before)
	putString(data, "after", p.After)
	data["commit_count"] = len(p.Commits)
	if p.HeadCommit != nil {
		putString(data, "head_commit_message", truncateText(p.HeadCommit.Message, maxTextBytes))
	}
	putString(data, "pusher", p.Pusher.Name)
	putString(data, "compare_url", p.Compare)
}

func (p githubPayload) pullRequestData(data map[string]any) {
	pr := p.PullRequest
	putNumber(data, "number", pr.Number)
	putString(data, "title", truncateText(pr.Title, maxTextBytes))
	putString(data, "url", pr.HTMLURL)
	putString(data, "state", pr.State)
	putString(data, "base_branch", pr.Base.Ref)
	putString(data, "head_branch", pr.Head.Ref)
	putString(data, "head_sha", pr.Head.SHA)
	putString(data, "author", pr.User.Login)
	data["draft"] = pr.Draft
	putLabels(data, pr.Labels)
	putString(data, "body", truncateText(pr.Body, maxBodyBytes))
}

func (p githubPayload) issueData(data map[string]any) {
	issue := p.Issue
	putNumber(data, "number", issue.Number)
	putString(data, "title", truncateText(issue.Title, maxTextBytes))
	putString(data, "url", issue.HTMLURL)
	putString(data, "state", issue.State)
	putString(data, "author", issue.User.Login)
	putLabels(data, issue.Labels)
	putString(data, "body", truncateText(issue.Body, maxBodyBytes))
}

func (p githubPayload) issueCommentData(data map[string]any) {
	putNumber(data, "number", p.Issue.Number)
	putString(data, "issue_title", truncateText(p.Issue.Title, maxTextBytes))
	putString(data, "comment_body", truncateText(p.Comment.Body, maxBodyBytes))
	putString(data, "comment_url", p.Comment.HTMLURL)
	putString(data, "author", p.Comment.User.Login)
}

func (p githubPayload) workflowRunData(data map[string]any) {
	run := p.WorkflowRun
	putString(data, "workflow_name", run.Name)
	putString(data, "conclusion", run.Conclusion)
	putString(data, "status", run.Status)
	putString(data, "run_url", run.HTMLURL)
	putString(data, "head_branch", run.HeadBranch)
	putString(data, "head_sha", run.HeadSHA)
	putString(data, "event", run.Event)
}

func (p githubPayload) releaseData(data map[string]any) {
	release := p.Release
	putString(data, "tag_name", release.TagName)
	putString(data, "name", release.Name)
	putString(data, "url", release.HTMLURL)
	data["draft"] = release.Draft
	data["prerelease"] = release.Prerelease
	putString(data, "author", release.Author.Login)
	putString(data, "body", truncateText(release.Body, maxBodyBytes))
}

func (p githubPayload) reviewData(data map[string]any) {
	putNumber(data, "number", p.PullRequest.Number)
	putString(data, "title", truncateText(p.PullRequest.Title, maxTextBytes))
	putString(data, "url", p.PullRequest.HTMLURL)
	putString(data, "state", p.Review.State)
	putString(data, "review_body", truncateText(p.Review.Body, maxBodyBytes))
	putString(data, "review_url", p.Review.HTMLURL)
	putString(data, "author", p.Review.User.Login)
}

func (p githubPayload) checkRunData(data map[string]any) {
	run := p.CheckRun
	putString(data, "check_name", run.Name)
	putString(data, "status", run.Status)
	putString(data, "conclusion", run.Conclusion)
	putString(data, "url", run.HTMLURL)
	putString(data, "head_sha", run.HeadSHA)
	putString(data, "branch", run.CheckSuite.HeadBranch)
}

// putString 写入非空字符串，避免缺字段时出现空值叶子（映射会命中空串而不是失败）。
func putString(data map[string]any, key, value string) {
	if value != "" {
		data[key] = value
	}
}

// putNumber 写入正整数编号；0 表示 payload 未提供该字段。
func putNumber(data map[string]any, key string, value int) {
	if value > 0 {
		data[key] = value
	}
}

// putLabels 把标签数组连接成字符串：事件映射只能沿 map 下钻，数组不能作为中间节点。
func putLabels(data map[string]any, labels []githubLabel) {
	names := make([]string, 0, len(labels))
	for _, label := range labels {
		if label.Name != "" {
			names = append(names, label.Name)
		}
	}
	if len(names) > 0 {
		data["labels"] = truncateText(strings.Join(names, ", "), maxTextBytes)
		raw, _ := json.Marshal(names)
		data["labels_json"] = string(raw)
	}
}

// truncateText 按字节上限截断 UTF-8 文本，并回退到完整字符边界，避免产生非法 UTF-8。
func truncateText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}
