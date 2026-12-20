package managed

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

// 由控制面测试传入实际 Prepare 输出，不在 Runner 内重造能力锁或个人连接。
func TestConfiguredProfileWireFixture(t *testing.T) {
	file := os.Getenv("FUSION_CONFIGURED_PROFILE_REQUEST")
	if file == "" {
		t.Skip("control-plane subprocess fixture")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var requests []managedrole.StartRequest
	if err = json.Unmarshal(raw, &requests); err != nil || len(requests) != 2 {
		t.Fatal("invalid fixture request")
	}
	clear(raw)
	root := filepath.Dir(file)
	for _, request := range requests {
		if err = request.Validate(); err != nil {
			t.Fatal(err)
		}
		owner := strings.TrimPrefix(request.SessionID, "session-")
		runtimeRoot := filepath.Join(root, owner)
		legacy := NewSupervisorManagedEngine(owner, runtimeRoot, nil)
		setTestMCPProxyCommand(legacy, os.Getenv("FUSION_CONFIGURED_PROFILE_PROXY"))
		session := &configuredProfileNative{t: t, root: runtimeRoot, request: request}
		engine := NewMemberExecutionEngine(legacy, session, 3)
		workspace := filepath.Join(runtimeRoot, "sessions", request.WorkspaceID, request.ConversationID)
		if err = os.MkdirAll(workspace, 0o700); err != nil {
			engine.Close()
			t.Fatal(err)
		}
		result, err := engine.Start(t.Context(), request, workspace)
		if err != nil {
			engine.Close()
			t.Fatal(err)
		}
		testManagedPollUntil(t, 10*time.Second, 10*time.Millisecond, func() bool {
			if result.State != managedrole.StateWorking {
				return true
			}
			result, err = engine.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: result.ExecutionID})
			if err != nil {
				engine.Close()
				t.Fatal(err)
			}
			return result.State != managedrole.StateWorking
		}, func() {})
		engine.Close()
		if result.State != managedrole.StateCompleted || result.Text != "fixture-completed" || !session.called.Load() {
			t.Fatalf("runner profile did not execute: state=%s error=%s", result.State, result.ErrorCode)
		}
		ledger, err := os.ReadFile(engine.path(result.ExecutionID))
		if err != nil {
			t.Fatal(err)
		}
		for _, values := range request.MCPSecrets {
			for _, secret := range values {
				if secret != "" && strings.Contains(string(ledger), secret) {
					t.Fatal("secret persisted in execution ledger")
				}
			}
		}
	}
}

type configuredProfileNative struct {
	t       *testing.T
	root    string
	request managedrole.StartRequest
	called  atomic.Bool
}

func (s *configuredProfileNative) Run(ctx context.Context, owner string, generation uint64, input native.RunRequest, emit func(native.Event) error) error {
	s.called.Store(true)
	if generation != 3 || input.MemberID != s.request.SessionID || input.RuntimeID != "codex" {
		return context.Canceled
	}
	home := filepath.Join(s.root, "sessions", input.WorkspaceID, input.ConversationID, ".agent-home", "members-memory", input.MemberID, ".codex", "skills")
	if owner == "alice" {
		if _, err := os.Stat(filepath.Join(home, "go", "SKILL.md")); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(home, "java")); !os.IsNotExist(err) {
			return context.Canceled
		}
		if len(input.MCPServers) != 0 {
			return context.Canceled
		}
	} else if owner == "carol" {
		if len(input.MCPServers) != 1 || input.MCPServers[0].Name != "review" || len(input.MCPServers[0].Headers) != 0 || !strings.HasPrefix(input.MCPServers[0].URL, "http://127.0.0.1:") {
			return context.Canceled
		}
		// 验证真实 mcp-proxy 已监听，避免探针触达外部供应商。
		endpoint, err := url.Parse(input.MCPServers[0].URL)
		if err != nil {
			return err
		}
		connection, err := net.DialTimeout("tcp", endpoint.Host, time.Second)
		if err != nil {
			return err
		}
		_ = connection.Close()
		data, _ := json.Marshal(input)
		if strings.Contains(string(data), "carol-token-value") || strings.Contains(string(data), "egress-carol") {
			return context.Canceled
		}
	} else {
		return context.Canceled
	}
	if err := emit(native.Event{Kind: "message", Text: "fixture-completed"}); err != nil {
		return err
	}
	return emit(native.Event{Kind: "completed"})
}
