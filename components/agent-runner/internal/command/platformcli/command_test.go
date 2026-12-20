package platformcli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	biz "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/platformcli"
	"github.com/spf13/cobra"
)

func newTestRoot(cfg biz.Config) *cobra.Command {
	root := &cobra.Command{Use: "skymythos", SilenceUsage: true}
	root.AddCommand(NewKnowledgeCommand(cfg), NewMemoryCommand(cfg), NewTasksCommand(cfg), NewProjectsCommand(cfg))
	return root
}

func execCLI(t *testing.T, cfg biz.Config, stdin string, args ...string) (string, error) {
	t.Helper()
	root := newTestRoot(cfg)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestPlatformCLIAllCommandsAndErrors(t *testing.T) {
	var seen []string
	var lastAuth string
	var unboundRecall bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		lastAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/knowledge/recall":
			if unboundRecall {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"status":"error","code":"knowledge.recall_unbound"}`))
				return
			}
			_, _ = w.Write([]byte(`{"evidenceId":"ev-1","authorizationMode":"live","query":"deploy","hits":[{"knowledgeBaseId":"kb-1","indexVersion":"rev-1","chunkId":"c1","pageId":"doc-1","path":"guide.md","title":"Guide","revision":1,"content":"hello deploy","score":0.9}]}`))
		case "/knowledge/report":
			if unboundRecall {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"status":"error","code":"knowledge.recall_unbound"}`))
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"rep-1","status":"accepted"}`))
		case "/knowledge/bases/list":
			_, _ = w.Write([]byte(`{"status":"ok","items":[{"knowledgeBaseId":"kb-1","name":"Shared"}],"count":1}`))
		case "/knowledge/documents/list":
			_, _ = w.Write([]byte(`{"status":"ok","items":[{"id":"doc-1","title":"Guide"}],"count":1}`))
		case "/knowledge/documents/get":
			_, _ = w.Write([]byte(`{"status":"ok","document":{"id":"doc-1","content":"body"}}`))
		case "/knowledge/documents/save":
			_, _ = w.Write([]byte(`{"status":"ok","document":{"id":"doc-2","revision":1},"searchable":true}`))
		case "/tasks/list":
			_, _ = w.Write([]byte(`{"tasks":[{"id":"task-1","title":"Fix bug","status":"running","flowId":"flow-1"}],"count":1}`))
		case "/projects/lookup":
			_, _ = w.Write([]byte(`{"status":"matched","items":[{"id":"proj-1","name":"demo"}],"total":1}`))
		case "/projects/repositories":
			_, _ = w.Write([]byte(`{"status":"matched","project":{"id":"proj-1"},"repositories":[{"path":"repo-a"}],"truncated":false}`))
		case "/memory/ls":
			_, _ = w.Write([]byte(`{"items":[{"virtualPath":"MEMORY.md","title":"Core","level":0,"revision":1}],"count":1}`))
		case "/memory/read":
			_, _ = w.Write([]byte(`{"document":{"virtualPath":"MEMORY.md","title":"Core","bodyMarkdown":"# Always test"}}`))
		case "/memory/search":
			_, _ = w.Write([]byte(`{"query":"test","items":[{"score":0.95,"document":{"id":"m1","virtualPath":"topics/ci.md","title":"CI","summary":"Run tests"}}],"count":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := map[string]string{
		biz.EnvEndpoint:        srv.URL,
		biz.EnvToken:           "tok-123",
		biz.EnvWorkNodeID:      "node-1",
		biz.EnvWorkNodeAttempt: "2",
	}
	cfg := biz.Config{Getenv: func(k string) string { return env[k] }, HTTPClient: srv.Client()}

	out, err := execCLI(t, cfg, "", "knowledge", "recall", "--query", "deploy", "--limit", "5")
	if err != nil || !strings.Contains(out, "## Guide (guide.md@1)") || lastAuth != "Bearer tok-123" {
		t.Fatalf("recall text failed: out=%q err=%v auth=%q", out, err, lastAuth)
	}
	out, err = execCLI(t, cfg, "", "knowledge", "recall", "--query", "deploy", "--json")
	if err != nil || !strings.Contains(out, `"evidenceId": "ev-1"`) {
		t.Fatalf("recall json failed: out=%q err=%v", out, err)
	}

	reportFile := filepath.Join(t.TempDir(), "report.json")
	reportJSON := `{"reportId":"rep-1","evidenceId":"ev-1","helpfulness":"helpful","uses":[{"knowledgeBaseId":"kb-1","documentId":"doc-1","revisionId":"rev-1","chunkId":"c1","usage":"cited"}],"issueCodes":[]}`
	if err := os.WriteFile(reportFile, []byte(reportJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = execCLI(t, cfg, "", "knowledge", "report", "--file", reportFile)
	if err != nil || !strings.Contains(out, `"status":"accepted"`) {
		t.Fatalf("report failed: out=%q err=%v", out, err)
	}

	out, err = execCLI(t, cfg, "", "knowledge", "bases", "--query", "Shared", "--json")
	if err != nil || !strings.Contains(out, "kb-1") {
		t.Fatalf("bases failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "knowledge", "docs", "list", "--kb", "kb-1", "--query", "Guide")
	if err != nil || !strings.Contains(out, "doc-1") {
		t.Fatalf("docs list failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "knowledge", "docs", "get", "--kb", "kb-1", "--doc", "doc-1")
	if err != nil || !strings.Contains(out, "body") {
		t.Fatalf("docs get failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "stdin-markdown", "knowledge", "docs", "save", "--kb", "kb-1", "--path", "new.md", "--title", "New", "--stdin", "--expected-revision", "0")
	if err != nil || !strings.Contains(out, "doc-2") {
		t.Fatalf("docs save stdin failed: out=%q err=%v", out, err)
	}

	contentFile := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(contentFile, []byte("file-body"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = execCLI(t, cfg, "", "knowledge", "docs", "save", "--kb", "kb-1", "--doc", "doc-2", "--title", "New", "--content-file", contentFile, "--expected-revision", "1", "--json")
	if err != nil || !strings.Contains(out, "doc-2") {
		t.Fatalf("docs save file failed: out=%q err=%v", out, err)
	}

	out, err = execCLI(t, cfg, "", "tasks", "list")
	if err != nil || !strings.Contains(out, "task-1") || !strings.Contains(out, "Fix bug") {
		t.Fatalf("tasks list text failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "tasks", "list", "--json")
	if err != nil || !strings.Contains(out, `"count": 1`) {
		t.Fatalf("tasks list json failed: out=%q err=%v", out, err)
	}

	out, err = execCLI(t, cfg, "", "projects", "lookup", "--query", "demo", "--include-archived")
	if err != nil || !strings.Contains(out, "proj-1") {
		t.Fatalf("projects lookup failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "projects", "repos", "--project", "proj-1", "--query", "repo-a")
	if err != nil || !strings.Contains(out, "repo-a") {
		t.Fatalf("projects repos failed: out=%q err=%v", out, err)
	}

	out, err = execCLI(t, cfg, "", "memory", "ls", "--prefix", "topics/")
	if err != nil || !strings.Contains(out, "MEMORY.md") {
		t.Fatalf("memory ls failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "memory", "read", "--path", "MEMORY.md")
	if err != nil || !strings.Contains(out, "# Always test") {
		t.Fatalf("memory read failed: out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "memory", "search", "--query", "test", "--json")
	if err != nil || !strings.Contains(out, `"topics/ci.md"`) {
		t.Fatalf("memory search failed: out=%q err=%v", out, err)
	}

	// 验证未绑定 recall 策略时输出友好提示而不是硬失败
	unboundRecall = true
	out, err = execCLI(t, cfg, "", "knowledge", "recall", "--query", "deploy")
	if err != nil || !strings.Contains(out, "No Project Knowledge Recall policy is bound to this task.") {
		t.Fatalf("unbound recall expected friendly notice, got out=%q err=%v", out, err)
	}
	out, err = execCLI(t, cfg, "", "knowledge", "report", "--file", reportFile)
	if err != nil || !strings.Contains(out, "No Project Knowledge Recall policy is bound to this task.") {
		t.Fatalf("unbound report expected friendly notice, got out=%q err=%v", out, err)
	}

	// 验证缺少环境变量时清晰报错
	emptyCfg := biz.Config{Getenv: func(string) string { return "" }}
	if _, err := execCLI(t, emptyCfg, "", "tasks", "list"); err == nil {
		t.Fatal("expected error when SKYMYTHOS_CLI_ENDPOINT/TOKEN are unset")
	}
	if _, err := execCLI(t, emptyCfg, "", "projects", "lookup"); err == nil {
		t.Fatal("expected error when SKYMYTHOS_CLI_ENDPOINT/TOKEN are unset")
	}
	if _, err := execCLI(t, emptyCfg, "", "knowledge", "bases"); err == nil {
		t.Fatal("expected error when SKYMYTHOS_CLI_ENDPOINT/TOKEN are unset")
	}

	// 验证非法 report 拒绝未知字段
	badReportFile := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badReportFile, []byte(`{"reportId":"r","evidenceId":"e","helpfulness":"helpful","uses":[],"answer":"leak"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execCLI(t, cfg, "", "knowledge", "report", "--file", badReportFile); err == nil {
		t.Fatal("expected error for unknown field in report")
	}
	if _, err := execCLI(t, cfg, "", "knowledge", "docs", "save", "--kb", "kb-1", "--title", "T", "--content", "c"); err == nil {
		t.Fatal("expected error when neither --path nor --doc is set")
	}
	if _, err := execCLI(t, cfg, "", "knowledge", "docs", "save", "--kb", "kb-1", "--path", "a.md", "--title", "T"); err == nil {
		t.Fatal("expected error when no content source is set")
	}
	var unused json.RawMessage
	_ = unused
}
