package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

type snapshotChat struct {
	*composerChat
	mu                                sync.Mutex
	reads, revisions, active, maximum int
	version, failure                  string
	models                            int
	started                           chan struct{}
	block                             chan struct{}
}

func newSnapshotChat() *snapshotChat {
	return &snapshotChat{composerChat: &composerChat{chatFilesStub: &chatFilesStub{}}, models: 2, version: "v1"}
}

func (s *snapshotChat) ListAvailableModels(_ context.Context, _ iam.Principal, _ string, _ chat.ConversationType, _ string) (chat.AvailableModels, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value := chat.AvailableModels{Models: []chat.AvailableModel{}}
	for i := 0; i < s.models; i++ {
		ref := chat.ModelRef{GatewayID: "g", Model: fmt.Sprint(i)}
		value.Models = append(value.Models, chat.AvailableModel{ModelRef: ref, DisplayName: "Model " + ref.Model})
	}
	return value, nil
}

func (s *snapshotChat) ListManagedRoleModels(ctx context.Context, p iam.Principal, ws string) (chat.AvailableModels, error) {
	return s.ListAvailableModels(ctx, p, ws, chat.ConversationTypeAgentSession, "")
}

type snapshotPersonalProviderChat struct{ *snapshotChat }

func (s snapshotPersonalProviderChat) ListPersonalSkybotModels(_ context.Context, p iam.Principal, workspace, runtime string) ([]chat.AvailableModel, error) {
	if p.SubjectID != "user-1" || workspace != "w" || runtime != "" && runtime != "pi" {
		return nil, nil
	}
	return []chat.AvailableModel{{ModelRef: chat.ModelRef{GatewayID: "personal-deepseek", Model: "deepseek-v4-flash"}, DisplayName: "DeepSeek"}}, nil
}

func TestPersonalSkyBotConfigurationIsSeparateFromStandardCatalog(t *testing.T) {
	h := New(Services{Chat: snapshotPersonalProviderChat{newSnapshotChat()}, BrowserSession: testOfficialModelBrowser("user-1")})
	for _, tc := range []struct {
		body     string
		status   int
		personal bool
	}{
		{`{"workspaceId":"w","snapshot":true,"purpose":"personal_skybot"}`, http.StatusOK, true},
		{`{"workspaceId":"w","snapshot":true}`, http.StatusOK, false},
		{`{"workspaceId":"w","snapshot":true,"purpose":"automation"}`, http.StatusBadRequest, false},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(tc.body)))
		if w.Code != tc.status || strings.Contains(w.Body.String(), "personal-deepseek") != tc.personal {
			t.Fatalf("config %s returned %d: %s", tc.body, w.Code, w.Body)
		}
	}
}

type snapshotQwenSubscriptionChat struct{ snapshotPersonalProviderChat }

func (s snapshotQwenSubscriptionChat) SandboxSubscriptionModels(context.Context, iam.Principal, chat.NativeConfigurationRequest) ([]chat.AvailableModel, error) {
	return []chat.AvailableModel{{ModelRef: chat.ModelRef{GatewayID: native.QwenSubscriptionGatewayID, Model: "qwen-plus"}, DisplayName: "Qwen Plus"}}, nil
}

func TestQwenSubscriptionSnapshotUsesStaticDefaultAndSkipsNativeProbe(t *testing.T) {
	t.Setenv(agentruntime.OptionalRuntimesEnv, "qwen")
	chatService := newSnapshotChat()
	service := snapshotQwenSubscriptionChat{snapshotPersonalProviderChat{chatService}}
	handler := New(Services{Chat: service, BrowserSession: testOfficialModelBrowser("user-1")})
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","snapshot":true,"purpose":"personal_skybot"}`)))
	var envelope struct{ Data chatConfiguration }
	if writer.Code != http.StatusOK || json.Unmarshal(writer.Body.Bytes(), &envelope) != nil {
		t.Fatalf("could not read configuration snapshot: %d", writer.Code)
	}
	var expectedProbes int
	var qwenFound bool
	for _, runtime := range envelope.Data.RuntimeConfigurations {
		if runtime.RuntimeID != "qwen" {
			expectedProbes += len(runtime.Configurations)
			continue
		}
		qwenFound = true
		if len(runtime.AvailableModels.Models) != 3 || runtime.AvailableModels.DefaultModelRef != nil || len(runtime.Configurations) != 3 {
			t.Fatalf("unexpected Qwen snapshot: %+v", runtime)
		}
		expectedProbes += 2
		option := runtime.Configurations[2]
		if option.ModelRef == nil || *option.ModelRef != runtime.AvailableModels.Models[2].ModelRef || option.ErrorCode != "" ||
			option.Configuration == nil || option.Configuration.CurrentWorkMode != "default" ||
			len(option.Configuration.WorkModes) != 1 || option.Configuration.WorkModes[0].ID != "default" {
			t.Fatalf("unexpected Qwen static configuration: %+v", option)
		}
	}
	if !qwenFound || len(envelope.Data.Runtimes) != len(agentruntime.Catalog()) {
		t.Fatal("Qwen runtime count mismatch")
	}
	chatService.mu.Lock()
	defer chatService.mu.Unlock()
	if chatService.revisions != expectedProbes || chatService.reads != expectedProbes {
		t.Fatalf("unexpected native probes: revisions=%d reads=%d want=%d", chatService.revisions, chatService.reads, expectedProbes)
	}
}

func TestQwenStandardChatConfigurationProbesManagedModel(t *testing.T) {
	chatService := newSnapshotChat()
	handler := New(Services{Chat: chatService})
	writer := httptest.NewRecorder()
	handler.ServeHTTP(writer, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(`{"workspaceId":"w","runtimeId":"qwen","modelRef":{"gatewayId":"g","model":"0"}}`)))
	var envelope struct{ Data chatConfiguration }
	if writer.Code != http.StatusOK || json.Unmarshal(writer.Body.Bytes(), &envelope) != nil {
		t.Fatalf("standard qwen config failed: %d %s", writer.Code, writer.Body.String())
	}
	if len(envelope.Data.AvailableModels.Models) != 2 || envelope.Data.SessionConfiguration == nil || envelope.Data.Thinking == nil || envelope.Data.Thinking.ConfigID != "qwen" {
		t.Fatalf("unexpected standard qwen configuration: %+v", envelope.Data)
	}
}

func (s *snapshotChat) NativeConfigurationRevision(_ context.Context, _ iam.Principal, _ chat.NativeConfigurationRequest) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revisions++
	return s.version, nil
}

func (s *snapshotChat) ReadNativeConfiguration(ctx context.Context, _ iam.Principal, q chat.NativeConfigurationRequest) (*native.SessionConfiguration, error) {
	s.mu.Lock()
	s.reads++
	s.active++
	if s.active > s.maximum {
		s.maximum = s.active
	}
	version, failure := s.version, s.failure
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.active--; s.mu.Unlock() }()
	if s.started != nil {
		s.started <- struct{}{}
	}
	if s.block != nil {
		select {
		case <-s.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if q.RuntimeID == failure {
		return nil, errors.New("secret /private/path")
	}
	return &native.SessionConfiguration{WorkModes: []native.WorkModeOption{{ID: "default", Name: version}}, CurrentWorkMode: "default", Thinking: &native.ThinkingConfiguration{ConfigID: q.RuntimeID, CurrentValue: q.ModelRef.Model, DefaultValue: q.ModelRef.Model}}, nil
}

func readSnapshot(t *testing.T, h *Handler, refresh bool) chatConfiguration {
	t.Helper()
	value, err := h.chatConfigurationSnapshot(t.Context(), iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"w"}}, chat.NativeConfigurationRequest{WorkspaceID: "w", Snapshot: true, Refresh: refresh})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestChatConfigurationSnapshotCachesEveryCombinationAndClones(t *testing.T) {
	s := newSnapshotChat()
	h := New(Services{Chat: s})
	value := readSnapshot(t, h, false)
	if len(value.RuntimeConfigurations) != len(value.Runtimes) {
		t.Fatal("runtime missing")
	}
	for _, runtime := range value.RuntimeConfigurations {
		if len(runtime.Configurations) != 2 {
			t.Fatal(runtime)
		}
		for _, model := range runtime.Configurations {
			if model.Configuration == nil || model.ErrorCode != "" || model.Configuration.Thinking.ConfigID != runtime.RuntimeID || model.Configuration.Thinking.CurrentValue != model.ModelRef.Model {
				t.Fatal(runtime)
			}
		}
	}
	count := s.reads
	value.RuntimeConfigurations[0].Configurations[0].Configuration.WorkModes[0].Name = "mutated"
	cached := readSnapshot(t, h, false)
	if s.reads != count || s.revisions != count*2 || cached.RuntimeConfigurations[0].Configurations[0].Configuration.WorkModes[0].Name != "v1" {
		t.Fatal("cache alias or repeated probe", s.reads, count)
	}
	s.version = "v2"
	changed := readSnapshot(t, h, false)
	if s.reads != count*2 || changed.RuntimeConfigurations[0].Configurations[0].Configuration.WorkModes[0].Name != "v2" {
		t.Fatal("revision did not invalidate")
	}
	s.models = 1
	changed = readSnapshot(t, h, false)
	if len(changed.RuntimeConfigurations[0].Configurations) != 1 {
		t.Fatal("catalog did not invalidate")
	}
}

func TestChatConfigurationSnapshotKeepsEveryModelBeyondCacheCapacity(t *testing.T) {
	s := newSnapshotChat()
	s.models = 130
	h := New(Services{Chat: s})
	value := readSnapshot(t, h, false)
	for _, runtime := range value.RuntimeConfigurations {
		if len(runtime.Configurations) != 130 || len(runtime.AvailableModels.Models) != 130 {
			t.Fatal("snapshot truncated", runtime.RuntimeID, len(runtime.Configurations))
		}
	}
	if s.reads != len(value.Runtimes)*130 || s.maximum > 2 {
		t.Fatal("missing or unbounded probes", s.reads, s.maximum)
	}
}

func TestChatConfigurationSnapshotRefreshReportsPartialFailureAndRecovers(t *testing.T) {
	s := newSnapshotChat()
	h := New(Services{Chat: s})
	before := readSnapshot(t, h, false)
	count := s.reads
	s.failure, s.version = before.Runtimes[0].RuntimeID, "v2"
	refreshed := readSnapshot(t, h, true)
	if s.reads != 2*count {
		t.Fatal("refresh did not probe every combination")
	}
	for _, runtime := range refreshed.RuntimeConfigurations {
		for _, entry := range runtime.Configurations {
			if runtime.RuntimeID == s.failure {
				if entry.ErrorCode != "unavailable" || entry.Configuration != nil {
					t.Fatal("failed probe hidden by stale configuration", entry)
				}
			} else if entry.ErrorCode != "" || entry.Configuration == nil || entry.Configuration.WorkModes[0].Name != "v2" {
				t.Fatal("healthy configuration lost", entry)
			}
		}
	}
	count = s.reads
	cached := readSnapshot(t, h, false)
	if s.reads != count || cached.RuntimeConfigurations[0].Configurations[0].ErrorCode != "unavailable" {
		t.Fatal("partial snapshot was not cached")
	}
	s.failure = ""
	recovered := readSnapshot(t, h, true)
	if s.reads != count+len(before.Runtimes)*s.models {
		t.Fatal("retry did not probe every combination")
	}
	for _, runtime := range recovered.RuntimeConfigurations {
		for _, entry := range runtime.Configurations {
			if entry.ErrorCode != "" || entry.Configuration == nil {
				t.Fatal("retry did not recover", entry)
			}
		}
	}
}

func TestChatConfigurationSnapshotReportsUnavailableWithoutSecrets(t *testing.T) {
	s := newSnapshotChat()
	h := New(Services{Chat: s})
	s.failure = "pi"
	for _, refresh := range []bool{false, true} {
		w := httptest.NewRecorder()
		body := fmt.Sprintf(`{"workspaceId":"w","snapshot":true,"refresh":%t}`, refresh)
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(body)))
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), `"errorCode":"unavailable"`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	value := readSnapshot(t, h, false)
	for _, runtime := range value.RuntimeConfigurations {
		for _, entry := range runtime.Configurations {
			if runtime.RuntimeID == "pi" && (entry.Configuration != nil || entry.ErrorCode != "unavailable") {
				t.Fatal(entry)
			}
		}
	}
	for _, body := range []string{`{"workspaceId":"other","snapshot":true}`, `{"workspaceId":"w","snapshot":true,"runtimeId":"pi"}`, `{"workspaceId":"w","refresh":true}`} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/chat/configuration", []byte(body)))
		if w.Code < 400 {
			t.Fatal("invalid scope accepted", body)
		}
	}
}

func TestChatConfigurationSnapshotScopeAndLocalDiscovery(t *testing.T) {
	s := newSnapshotChat()
	h := New(Services{Chat: s})
	readSnapshot(t, h, false)
	count := s.reads
	q := chat.NativeConfigurationRequest{WorkspaceID: "w", Snapshot: true}
	for _, scope := range []struct{ owner, workspace, machine string }{{"other", "w", ""}, {"user", "other", ""}, {"user", "w", "machine-a"}, {"user", "w", "machine-b"}} {
		q.WorkspaceID = scope.workspace
		value, err := h.chatConfigurationSnapshot(executionenvironment.WithMachine(t.Context(), scope.machine), iam.Principal{SubjectID: scope.owner, WorkspaceIDs: []string{scope.workspace}}, q)
		if err != nil || s.reads == count {
			t.Fatal("scope shared", scope, err)
		}
		if scope.machine != "" && (value.RuntimeConfigurations[0].Configurations[0].ModelRef != nil || len(value.AvailableModels.Models) != 0) {
			t.Fatal("local requires gateway")
		}
		count = s.reads
	}
}

func TestChatConfigurationSnapshotCancellationReclaimsWorkers(t *testing.T) {
	s := newSnapshotChat()
	s.started, s.block = make(chan struct{}, 100), make(chan struct{})
	h := New(Services{Chat: s})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := h.chatConfigurationSnapshot(ctx, iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"w"}}, chat.NativeConfigurationRequest{WorkspaceID: "w", Snapshot: true})
		done <- err
	}()
	<-s.started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != 0 || s.maximum > 2 {
		t.Fatal("leaked or unbounded workers", s.active, s.maximum)
	}
}
