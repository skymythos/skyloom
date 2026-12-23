package taskqueue

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	git "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type auditMRRepository struct {
	Store
	sources []MergeRequestSource
}

func (a auditMRRepository) MergeRequestSources(context.Context, string, string) ([]MergeRequestSource, error) {
	return a.sources, nil
}

// 仅隔离数据库缓存与内存审计来源；真实远端 PR 不代表生产 Task 关联。
func TestLiveMergeRequestAudit(t *testing.T) {
	if os.Getenv("FUSION_LIVE_MR_VERIFY") != "1" {
		t.Skip("set FUSION_LIVE_MR_VERIFY=1 for live provider audit")
	}
	if os.Getenv("FUSION_TEST_DATABASE_URL") == "" {
		t.Fatal("FUSION_TEST_DATABASE_URL required")
	}
	token, err := exec.CommandContext(t.Context(), "gh", "auth", "token").Output()
	if err != nil || len(strings.TrimSpace(string(token))) == 0 {
		t.Fatal("GitHub credentials unavailable")
	}
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := Store{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	registry := git.NewService(nil, nil)
	credential := git.ResolvedCredential{Selection: git.Selection{Provider: git.ProviderGitHub, RepositoryAuthority: "github.com:443"}, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Secret: strings.TrimSpace(string(token))}
	samples := []struct {
		repo   string
		number int
		state  string
	}{
		{"SkyMythos-ai/fusion-harness", 129, "merged"}, {"SkyMythos-ai/fusion-harness", 105, "closed"}, {"avatr-ai/easy-filebeat", 2, "open"}, {"kubernetes/kubernetes", 143549, "draft"},
	}
	sources := []MergeRequestSource{}
	for _, sample := range samples {
		repository := "https://github.com/" + sample.repo
		state, e := registry.ReadMergeRequest(t.Context(), credential, repository, sample.number)
		if e != nil {
			t.Fatalf("read %s #%d: %v", sample.repo, sample.number, e)
		}
		if state.State != sample.state {
			t.Fatalf("%s #%d expected %s got %s", sample.repo, sample.number, sample.state, state.State)
		}
		t.Logf("%s %s created=%s merged=%v", state.URL, state.State, state.CreatedAt.Format(time.RFC3339), state.MergedAt)
		sources = append(sources, MergeRequestSource{TaskID: "audit-" + sample.state, Repository: repository, Provider: "github", Number: sample.number})
	}
	duplicate := sources[0]
	duplicate.TaskID = "audit-second"
	sources = append(sources, duplicate)
	var calls atomic.Int32
	reporter := MergeRequestReporter{Repository: auditMRRepository{Store: store, sources: sources}, Authorize: func(context.Context, MergeRequestSource) error { return nil }, Read: func(ctx context.Context, s MergeRequestSource) (git.MergeRequestState, error) {
		calls.Add(1)
		return registry.ReadMergeRequest(ctx, credential, s.Repository, s.Number)
	}}
	end := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)
	query := MergeRequestQuery{WorkspaceID: "audit-only", From: end.Add(-7 * 24 * time.Hour), To: end, Page: 1, Size: 2}
	first, err := reporter.Report(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 4 || first.Unknown != 0 || calls.Load() != 4 || first.MergedInPeriod == nil || *first.MergedInPeriod != 1 {
		t.Fatalf("unexpected audit counts total=%d unknown=%d calls=%d merged=%v", first.Total, first.Unknown, calls.Load(), first.MergedInPeriod)
	}
	for _, state := range []string{"draft", "open", "closed", "merged"} {
		if first.Counts[state] != 1 {
			t.Fatalf("four-state counts %v", first.Counts)
		}
	}
	if first.Known != 4 || first.Stale != 0 {
		t.Fatalf("known=%d stale=%d", first.Known, first.Stale)
	}
	t.Logf("four-state counts=%v known=%d stale=%d created7=%d merged7=%d", first.Counts, first.Known, first.Stale, *first.CreatedInPeriod, *first.MergedInPeriod)
	query.Page = 2
	second, err := reporter.Report(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if second.Total != first.Total || second.KnownMergedInPeriod != first.KnownMergedInPeriod || calls.Load() != 4 {
		t.Fatal("pagination or cache changed summary")
	}
	found := false
	for _, item := range append(first.Items, second.Items...) {
		if item.Number == 129 && len(item.SourceTaskIDs) == 2 {
			found = true
		}
	}
	if !found {
		t.Fatal("duplicate sources missing")
	}
	query.From = end.Add(-30 * 24 * time.Hour)
	thirty, err := reporter.Report(t.Context(), query)
	if err != nil || thirty.MergedInPeriod == nil || *thirty.MergedInPeriod != 1 {
		t.Fatalf("30 day count failed: %v", err)
	}
}

// 可选外部清单只提供远端编号，状态仍由真实 Provider 读取；不创建业务 Task。
func TestLiveMergeRequestFullAudit(t *testing.T) {
	if os.Getenv("FUSION_LIVE_MR_VERIFY") != "1" {
		t.Skip("live audit disabled")
	}
	dir := os.Getenv("FUSION_LIVE_MR_LIST_DIR")
	if dir == "" {
		t.Skip("external audit list not supplied")
	}
	if os.Getenv("FUSION_TEST_DATABASE_URL") == "" {
		t.Fatal("database required")
	}
	token, err := exec.CommandContext(t.Context(), "gh", "auth", "token").Output()
	if err != nil || len(strings.TrimSpace(string(token))) == 0 {
		t.Fatal("GitHub credentials unavailable")
	}
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := Store{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	sources := []MergeRequestSource{}
	for _, entry := range []struct{ file, repo string }{{"fusion-harness-events.jsonl", "SkyMythos-ai/fusion-harness"}, {"ai-gateway-events.jsonl", "apigo-labs/ai-gateway"}} {
		f, e := os.Open(dir + "/" + entry.file)
		if e != nil {
			t.Fatal(e)
		}
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			var row struct {
				Number int `json:"number"`
			}
			if e = json.Unmarshal(scan.Bytes(), &row); e != nil || row.Number <= 0 {
				_ = f.Close()
				t.Fatal("invalid audit list")
			}
			sources = append(sources, MergeRequestSource{TaskID: fmt.Sprintf("audit-%s-%d", entry.repo, row.Number), Repository: "https://github.com/" + entry.repo, Provider: "github", Number: row.Number})
		}
		e = scan.Err()
		if closeErr := f.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	if len(sources) != 130 {
		t.Fatalf("unexpected source count %d", len(sources))
	}
	registry := git.NewService(nil, nil)
	credential := git.ResolvedCredential{Selection: git.Selection{Provider: git.ProviderGitHub, RepositoryAuthority: "github.com:443"}, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Secret: strings.TrimSpace(string(token))}
	var calls atomic.Int32
	reporter := MergeRequestReporter{Repository: auditMRRepository{Store: store, sources: sources}, Authorize: func(context.Context, MergeRequestSource) error { return nil }, Read: func(ctx context.Context, s MergeRequestSource) (git.MergeRequestState, error) {
		calls.Add(1)
		return registry.ReadMergeRequest(ctx, credential, s.Repository, s.Number)
	}}
	end := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)
	q := MergeRequestQuery{WorkspaceID: "audit-full", From: end.Add(-7 * 24 * time.Hour), To: end, Page: 1, Size: 100}
	var report MergeRequestReport
	for i := range 7 {
		before := calls.Load()
		report, err = reporter.Report(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("round=%d known=%d unknown=%d calls=%d", i+1, report.Known, report.Unknown, calls.Load()-before)
		if calls.Load()-before > 20 {
			t.Fatal("refresh budget exceeded")
		}
	}
	if report.Total != 130 || report.Unknown != 0 || report.MergedInPeriod == nil || *report.MergedInPeriod != 7 || report.CreatedInPeriod == nil || *report.CreatedInPeriod != 7 {
		t.Fatalf("7 day total=%d known=%d unknown=%d created=%v merged=%v", report.Total, report.Known, report.Unknown, report.CreatedInPeriod, report.MergedInPeriod)
	}
	if report.Known != 130 || report.Stale != 0 || report.Counts["merged"] != 117 || report.Counts["closed"] != 13 || report.Counts["open"] != 0 || report.Counts["draft"] != 0 {
		t.Fatalf("distribution counts=%v known=%d stale=%d", report.Counts, report.Known, report.Stale)
	}
	t.Logf("full counts=%v known=%d stale=%d created7=%d merged7=%d", report.Counts, report.Known, report.Stale, *report.CreatedInPeriod, *report.MergedInPeriod)
	q.From = end.Add(-30 * 24 * time.Hour)
	q.Page = 2
	report, err = reporter.Report(t.Context(), q)
	if err != nil || report.MergedInPeriod == nil || *report.MergedInPeriod != 115 || report.CreatedInPeriod == nil || *report.CreatedInPeriod != 128 || report.Total != 130 {
		t.Fatalf("30 day report total=%d known=%d unknown=%d err=%v", report.Total, report.Known, report.Unknown, err)
	}
	t.Logf("created30=%d merged30=%d", *report.CreatedInPeriod, *report.MergedInPeriod)
}
