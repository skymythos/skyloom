package development

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type groupProcessObservation struct {
	Home, Token, Directory string
	PID                    int
}

func TestGroupNativeProfilesCredentialsAndProcessCleanup(t *testing.T) {
	host := newTestGroupHost(t)
	script := host.cfg.sessions.Commands["claude"][1]
	content, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	record := `  json.dump({'Home':os.environ['HOME'],'Token':os.environ.get('ANTHROPIC_AUTH_TOKEN'),'Directory':os.getcwd(),'PID':os.getpid()},open(os.path.join(os.environ['HOME'],'observed.json'),'w'))
`
	content = []byte(strings.Replace(string(content), " elif method=='session/new':\n", " elif method=='session/new':\n"+record, 1))
	if err := os.WriteFile(script, content, 0700); err != nil {
		t.Fatal(err)
	}
	var observed []groupProcessObservation
	for _, user := range []string{"alice", "bob"} {
		prepareGroupConversation(t, host, user)
		actor := host.actors[user]
		for _, turn := range []string{"turn-one", "turn-two"} {
			request := native.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: turn, RuntimeID: "claude", RuntimeGeneration: 7, Prompt: "continue", ActionMode: "automatic", Model: native.Model{Protocol: "anthropic-messages", BaseURL: "https://fixture.example", APIKey: user + "-credential", ModelID: "test", Identity: user}}
			if err := actor.sessions.Run(t.Context(), user, 7, request, func(native.Event) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		home := filepath.Join(host.cfg.root, user, "sessions", "workspace", "conversation", ".agent-home")
		data, err := os.ReadFile(filepath.Join(home, "observed.json"))
		if err != nil {
			t.Fatal(err)
		}
		var observation groupProcessObservation
		if err := json.Unmarshal(data, &observation); err != nil {
			t.Fatal(err)
		}
		if observation.Home != home || observation.Directory != host.cfg.workdir || observation.Token != user+"-credential" {
			t.Fatalf("credentials crossed actors: %+v", observation)
		}
		counter, err := os.ReadFile(filepath.Join(home, "counter"))
		if err != nil || string(counter) != "2" {
			t.Fatalf("profile reuse: %s %v", counter, err)
		}
		observed = append(observed, observation)
	}
	if observed[0].PID == observed[1].PID {
		t.Fatal("actors shared native process")
	}
	host.Close()
	for _, observation := range observed {
		waitGroupProcessExit(t, observation.PID)
	}
}

func prepareGroupConversation(t *testing.T, host *groupHost, user string) {
	t.Helper()
	data, _ := json.Marshal(api.Conversation{ID: "conversation", WorkspaceID: "workspace", UserID: user, Type: "agent_session", RuntimeID: "claude", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 7})
	response, err := host.Call(groupIncoming(t.Context(), user), &api.Request{Operation: "prepare", WorkspaceID: "workspace", Value: data})
	if err != nil || response.Error != "" {
		t.Fatalf("prepare: %v %+v", err, response)
	}
}

func TestGroupCloseReapsActiveHTTPNativeProcess(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	prepareGroupConversation(t, host, "alice")
	script := host.cfg.sessions.Commands["claude"][1]
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	block := " elif method=='session/prompt':\n  import time\n  open(os.path.join(os.environ['HOME'],'active-pid'),'w').write(str(os.getpid()))\n  time.sleep(60)\n"
	data = []byte(strings.Replace(string(data), " elif method=='session/prompt':\n", block, 1))
	if err := os.WriteFile(script, data, 0700); err != nil {
		t.Fatal(err)
	}
	input := native.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation", TurnID: "turn", RuntimeID: "claude", RuntimeGeneration: 7, Prompt: "work", ActionMode: "automatic", Model: native.Model{Protocol: "anthropic-messages", BaseURL: "https://fixture.example", APIKey: "alice-credential", ModelID: "test"}}
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost, native.RunPath, strings.NewReader(string(body)))
	request.Header.Set("X-Fusion-Group-Id", "group-a")
	request.Header.Set("X-Forwarded-User", "alice")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	done := make(chan struct{})
	go func() { host.serveHTTP(httptest.NewRecorder(), request); close(done) }()
	pid := waitGroupNativePID(t, filepath.Join(host.cfg.root, "alice", "sessions", "workspace", "conversation", ".agent-home", "active-pid"))
	host.Close()
	<-done
	waitGroupProcessExit(t, pid)
}

func waitGroupNativePID(t *testing.T, path string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(string(data)); err == nil {
				return pid
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("native process did not start")
			return 0
		case <-ticker.C:
		}
	}
}

func waitGroupProcessExit(t *testing.T, pid int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for syscall.Kill(pid, 0) == nil {
		select {
		case <-ctx.Done():
			t.Fatalf("native process %d survived close", pid)
		case <-ticker.C:
		}
	}
}

func TestGroupSharedWorkspaceAndDuplicateHTTPIdentity(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	for _, user := range []string{"alice", "bob"} {
		request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", strings.NewReader(`{"workspaceId":"workspace","conversationId":"conversation"}`))
		request.Header.Set("X-Fusion-Group-Id", "group-a")
		request.Header.Set("X-Forwarded-User", user)
		request.Header.Set("X-Fusion-Runtime-Generation", "7")
		response := httptest.NewRecorder()
		host.serveHTTP(response, request)
		if response.Code != 200 || !strings.Contains(response.Body.String(), host.cfg.workdir) {
			t.Fatalf("workspace not shared: %d %s", response.Code, response.Body.String())
		}
		if user == "bob" {
			request.Header.Set("X-Forwarded-User", "group-a")
			denied := httptest.NewRecorder()
			host.serveHTTP(denied, request)
			if denied.Code != http.StatusForbidden {
				t.Fatal("group resource accepted as actor")
			}
			request.Header.Set("X-Forwarded-User", user)
		}
		request.Header.Add("X-Forwarded-User", "eve")
		response = httptest.NewRecorder()
		host.serveHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("duplicate actor accepted: %d", response.Code)
		}
	}
	if len(host.actors) != 2 {
		t.Fatalf("unexpected actors: %d", len(host.actors))
	}
}

func TestGroupSnapshotRejectsOtherGroupBeforeActorCreation(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	request := &api.Request{Operation: "group-context.apply", GroupContext: &api.GroupContextOperation{Snapshot: &gc.Snapshot{GroupChatID: "other"}}}
	if _, err := host.Call(groupIncoming(t.Context(), "alice"), request); err == nil {
		t.Fatal("other group snapshot accepted")
	}
	if len(host.actors) != 0 {
		t.Fatal("invalid snapshot created actor")
	}
}
