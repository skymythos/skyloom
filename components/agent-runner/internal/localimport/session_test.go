package localimport

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSessionFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanSessionsCodexAndClaude(t *testing.T) {
	root := t.TempDir()
	codexDir := filepath.Join(root, ".codex")
	claudeDir := filepath.Join(root, ".claude")
	projA := filepath.Join(root, "work", "repo-a")
	projB := filepath.Join(root, "work", "repo-b")

	// Codex response_item session with injected environment_context to skip.
	codexSession1 := strings.Join([]string{
		fmt.Sprintf(`{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"codex-1","cwd":%q,"timestamp":"2026-12-01T10:00:00Z"}}`, projA),
		`{"timestamp":"2026-12-01T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context><cwd>/tmp</cwd></environment_context>"}]}}`,
		`{"timestamp":"2026-12-01T10:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"请帮我排查登录 500 错误"}]}}`,
		`{"timestamp":"2026-12-01T10:00:05Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已定位到空指针异常。"}]}}`,
	}, "\n")
	writeSessionFile(t, filepath.Join(codexDir, "sessions", "2026", "12", "01", "rollout-1.jsonl"), codexSession1)

	// Codex event_msg fallback in archived_sessions.
	codexSession2 := strings.Join([]string{
		fmt.Sprintf(`{"timestamp":"2026-12-02T09:00:00Z","type":"session_meta","payload":{"id":"codex-2","cwd":%q}}`, projB),
		`{"timestamp":"2026-12-02T09:00:01Z","type":"event_msg","payload":{"type":"user_message","message":"生成发布检查清单"}}`,
		`{"timestamp":"2026-12-02T09:00:03Z","type":"event_msg","payload":{"type":"agent_message","message":"以下是发布检查清单。"}}`,
	}, "\n")
	writeSessionFile(t, filepath.Join(codexDir, "archived_sessions", "rollout-2.jsonl"), codexSession2)

	// Claude Code session with summary, tool_use/thinking filtering, sidechain/meta skipping.
	claudeSession := strings.Join([]string{
		`{"type":"summary","summary":"重构订单状态机"}`,
		fmt.Sprintf(`{"type":"user","sessionId":"claude-1","cwd":%q,"timestamp":"2026-12-03T08:00:00Z","isMeta":true,"message":{"role":"user","content":"internal meta"}}`, projA),
		fmt.Sprintf(`{"type":"user","sessionId":"claude-1","cwd":%q,"timestamp":"2026-12-03T08:00:01Z","message":{"role":"user","content":[{"type":"text","text":"<local-command-stdout>ok</local-command-stdout>"}]}}`, projA),
		fmt.Sprintf(`{"type":"user","sessionId":"claude-1","cwd":%q,"timestamp":"2026-12-03T08:00:02Z","message":{"role":"user","content":"先看下订单表结构"}}`, projA),
		fmt.Sprintf(`{"type":"assistant","sessionId":"claude-1","cwd":%q,"timestamp":"2026-12-03T08:00:04Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"..."},{"type":"tool_use","id":"t1","name":"Read"},{"type":"text","text":"订单表包含 status 和 revision 字段。"}]}}`, projA),
		fmt.Sprintf(`{"type":"user","sessionId":"claude-1","cwd":%q,"timestamp":"2026-12-03T08:00:05Z","isSidechain":true,"message":{"role":"user","content":"sidechain msg"}}`, projA),
	}, "\n")
	writeSessionFile(t, filepath.Join(claudeDir, "projects", "-work-repo-a", "claude-1.jsonl"), claudeSession)
	// Subagent file must be ignored.
	writeSessionFile(t, filepath.Join(claudeDir, "projects", "-work-repo-a", "agent-sub.jsonl"),
		fmt.Sprintf(`{"type":"user","sessionId":"sub","cwd":%q,"timestamp":"2026-12-04T08:00:00Z","message":{"role":"user","content":"subagent prompt"}}`, projA))
	// Empty / assistant-only session must be ignored.
	writeSessionFile(t, filepath.Join(claudeDir, "projects", "-work-repo-a", "empty.jsonl"),
		`{"type":"assistant","sessionId":"empty","timestamp":"2026-12-04T08:00:00Z","message":{"role":"assistant","content":"hi"}}`)

	paths := Paths{Home: root, Codex: codexDir, Claude: claudeDir}

	manifest, err := ScanWithOptions(ScanOptions{Paths: paths, IncludeGlobal: true})
	if err != nil {
		t.Fatalf("ScanWithOptions global: %v", err)
	}
	if len(manifest.Items) != 3 {
		t.Fatalf("got %d items, want 3: %#v", len(manifest.Items), manifest.Items)
	}
	if manifest.Items[0].Kind != "session" || manifest.Items[0].Source != "claude" || manifest.Items[0].Name != "重构订单状态机" {
		t.Fatalf("unexpected newest session: %#v", manifest.Items[0])
	}
	if len(manifest.Items[0].Session.Messages) != 2 || manifest.Items[0].Session.Messages[1].Text != "订单表包含 status 和 revision 字段。" {
		t.Fatalf("unexpected claude messages: %#v", manifest.Items[0].Session.Messages)
	}
	if manifest.Items[1].Source != "codex" || manifest.Items[1].Session.SessionID != "codex-2" {
		t.Fatalf("unexpected second session: %#v", manifest.Items[1])
	}
	if manifest.Items[2].Source != "codex" || len(manifest.Items[2].Session.Messages) != 2 || manifest.Items[2].Session.Messages[0].Text != "请帮我排查登录 500 错误" {
		t.Fatalf("unexpected first codex session: %#v", manifest.Items[2])
	}

	// Project-only scan filters sessions by cwd.
	projectManifest, err := ScanWithOptions(ScanOptions{Paths: paths, IncludeGlobal: false, ProjectDirs: []string{projB}})
	if err != nil {
		t.Fatalf("ScanWithOptions project: %v", err)
	}
	if len(projectManifest.Items) != 1 || projectManifest.Items[0].Session.SessionID != "codex-2" {
		t.Fatalf("project filter got %#v, want only codex-2", projectManifest.Items)
	}
}

func TestScanSessionsTruncatesAndCapsNewest(t *testing.T) {
	root := t.TempDir()
	codexDir := filepath.Join(root, ".codex")
	claudeDir := filepath.Join(root, ".claude")

	// Create 35 sessions; only newest 30 should be returned.
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range 35 {
		ts := baseTime.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"user_message","message":"msg-%02d"}}`, ts, i)
		writeSessionFile(t, filepath.Join(codexDir, "sessions", fmt.Sprintf("s-%02d.jsonl", i)), line)
	}

	// Create one oversized session with 90 messages and a 20KiB message.
	var lines []string
	big := strings.Repeat("x", 20<<10)
	for i := range 90 {
		ts := baseTime.Add(24*time.Hour + time.Duration(i)*time.Second).Format(time.RFC3339)
		txt := fmt.Sprintf("turn-%02d", i)
		if i == 89 {
			txt = big
		}
		lines = append(lines, fmt.Sprintf(`{"type":"user","sessionId":"big","timestamp":%q,"message":{"role":"user","content":%q}}`, ts, txt))
	}
	writeSessionFile(t, filepath.Join(claudeDir, "projects", "p", "big.jsonl"), strings.Join(lines, "\n"))

	manifest, err := Scan(Paths{Home: root, Codex: codexDir, Claude: claudeDir})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(manifest.Items) != maxScannedSessions {
		t.Fatalf("got %d sessions, want %d", len(manifest.Items), maxScannedSessions)
	}
	newest := manifest.Items[0]
	if newest.Session.SessionID != "big" || !newest.Session.Truncated || len(newest.Session.Messages) != maxSessionMessages {
		t.Fatalf("unexpected truncation result: id=%s truncated=%v count=%d", newest.Session.SessionID, newest.Session.Truncated, len(newest.Session.Messages))
	}
	last := newest.Session.Messages[len(newest.Session.Messages)-1]
	if len(last.Text) > maxSessionMessageBytes {
		t.Fatalf("last message len=%d exceeds %d", len(last.Text), maxSessionMessageBytes)
	}
}
