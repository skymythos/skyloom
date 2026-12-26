package autopilot_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

type fakeOrch struct {
	runs          map[string]managed.RunRecord
	live          *managed.LiveHub
	submitErr     error
	appendErr     error
	resolveErr    error
	resolveWon    bool
	cancelErr     error
	lastSubmitted managed.RunSpec
	lastDecision  managed.ToolApprovalDecision
}

func newFakeOrch() *fakeOrch {
	return &fakeOrch{
		runs:       make(map[string]managed.RunRecord),
		live:       managed.NewLiveHub(16),
		resolveWon: true,
	}
}

func (f *fakeOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	f.lastSubmitted = spec
	if f.submitErr != nil {
		return managed.RunRecord{}, f.submitErr
	}
	rec := managed.RunRecord{
		WorkspaceID: spec.WorkspaceID,
		RunID:       spec.RunID,
		State:       managed.StateWaiting,
		WaitKind:    managed.WaitKindIdleWarm,
		Result:      managed.RunResult{TurnCount: 1},
		UpdatedAt:   time.Now().UTC(),
	}
	f.runs[spec.WorkspaceID+":"+spec.RunID] = rec
	return rec, nil
}

func (f *fakeOrch) GetRun(_ context.Context, workspaceID, runID string) (managed.RunRecord, error) {
	rec, ok := f.runs[workspaceID+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return rec, nil
}

func (f *fakeOrch) AppendSessionTurn(_ context.Context, workspaceID, runID, _ string) (managed.RunRecord, error) {
	if f.appendErr != nil {
		return managed.RunRecord{}, f.appendErr
	}
	rec, ok := f.runs[workspaceID+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	rec.Result.TurnCount++
	rec.State = managed.StateRunning
	rec.WaitKind = ""
	f.runs[workspaceID+":"+runID] = rec
	return rec, nil
}

func (f *fakeOrch) ResolveToolApproval(_ context.Context, workspaceID, runID, _ string, _ uint64, decision managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	f.lastDecision = decision
	if f.resolveErr != nil {
		return managed.RunRecord{}, false, f.resolveErr
	}
	if !f.resolveWon {
		return managed.RunRecord{}, false, nil
	}
	rec, ok := f.runs[workspaceID+":"+runID]
	if !ok {
		return managed.RunRecord{}, false, managed.ErrRunNotFound
	}
	rec.State = managed.StateRunning
	rec.WaitKind = ""
	rec.PendingApproval = nil
	rec.Result.LastApprovalDecision = &decision
	f.runs[workspaceID+":"+runID] = rec
	return rec, true, nil
}

func (f *fakeOrch) CancelRun(_ context.Context, workspaceID, runID, reason string) (managed.RunRecord, error) {
	if f.cancelErr != nil {
		return managed.RunRecord{}, f.cancelErr
	}
	rec, ok := f.runs[workspaceID+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	rec.State = managed.StateCanceled
	rec.ErrorMessage = reason
	f.runs[workspaceID+":"+runID] = rec
	return rec, nil
}

func (f *fakeOrch) Live() *managed.LiveHub { return f.live }

func memberPrincipal(id, ws string, role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{
		SubjectID:    id,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: ws, Role: role}},
	}
}

func validAgent(ws string) autopilot.ManagedAgent {
	return autopilot.ManagedAgent{
		WorkspaceID:  ws,
		Slug:         "triage-bot",
		Name:         "Triage Bot",
		SourceMode:   autopilot.SourceModeDirect,
		Instructions: "Answer user questions carefully.",
		MCPBindings: []autopilot.MCPBinding{{
			MCPID:          "mcp-1",
			CredentialMode: autopilot.CredentialModeWorkspace,
			ToolPolicies:   map[string]managed.ToolPolicy{"lookup": managed.ToolPolicyAsk},
		}},
	}
}

func TestValidateManagedAgentRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name  string
		build func() autopilot.ManagedAgent
	}{
		{name: "bad slug", build: func() autopilot.ManagedAgent { a := validAgent("ws-1"); a.Slug = "BAD"; return a }},
		{name: "empty name", build: func() autopilot.ManagedAgent { a := validAgent("ws-1"); a.Name = "  "; return a }},
		{name: "long name", build: func() autopilot.ManagedAgent { a := validAgent("ws-1"); a.Name = strings.Repeat("a", 201); return a }},
		{name: "bad source", build: func() autopilot.ManagedAgent { a := validAgent("ws-1"); a.SourceMode = "other"; return a }},
		{name: "missing employee ref", build: func() autopilot.ManagedAgent {
			a := validAgent("ws-1")
			a.SourceMode = autopilot.SourceModeEmployee
			return a
		}},
		{name: "empty mcpId", build: func() autopilot.ManagedAgent {
			a := validAgent("ws-1")
			a.MCPBindings = []autopilot.MCPBinding{{MCPID: ""}}
			return a
		}},
		{name: "bad cred mode", build: func() autopilot.ManagedAgent {
			a := validAgent("ws-1")
			a.MCPBindings = []autopilot.MCPBinding{{MCPID: "m", CredentialMode: "bad"}}
			return a
		}},
		{name: "bad tool policy", build: func() autopilot.ManagedAgent {
			a := validAgent("ws-1")
			a.MCPBindings = []autopilot.MCPBinding{{MCPID: "m", ToolPolicies: map[string]managed.ToolPolicy{"x": "other"}}}
			return a
		}},
	}
	for _, tc := range cases {
		if err := autopilot.ValidateManagedAgent(tc.build()); !errors.Is(err, autopilot.ErrInvalid) {
			t.Fatalf("%s: got %v, want ErrInvalid", tc.name, err)
		}
	}
}

func TestAgentLifecycleSavePublishAndDeleteAuth(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	svc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Now: func() time.Time { return now }}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)
	other := memberPrincipal("u-other", "ws-1", iam.WorkspaceMember)
	admin := memberPrincipal("u-admin", "ws-1", iam.WorkspaceAdmin)

	created, err := svc.SaveAgent(t.Context(), owner, validAgent("ws-1"), 0)
	if err != nil || created.Revision != 1 || created.CreatedBy != "u-owner" {
		t.Fatalf("SaveAgent create = %+v, err=%v", created, err)
	}
	v1, err := svc.PublishAgent(t.Context(), owner, "ws-1", created.ID)
	if err != nil || v1.Version != 1 || v1.Digest == "" {
		t.Fatalf("PublishAgent = %+v, err=%v", v1, err)
	}
	cur, err := svc.GetAgent(t.Context(), owner, "ws-1", created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveAgent(t.Context(), owner, cur, 99); !errors.Is(err, autopilot.ErrConflict) {
		t.Fatalf("expected CAS conflict, got %v", err)
	}
	updated, err := svc.SaveAgent(t.Context(), other, autopilot.ManagedAgent{
		ID: created.ID, WorkspaceID: "ws-1", Slug: created.Slug, Name: "Updated",
	}, cur.Revision)
	if err != nil || updated.CreatedBy != "u-owner" || *updated.PublishedVersion != 1 {
		t.Fatalf("SaveAgent update = %+v, err=%v", updated, err)
	}
	if list, err := svc.ListAgents(t.Context(), other, "ws-1"); err != nil || len(list) != 1 {
		t.Fatalf("ListAgents = %d, err=%v", len(list), err)
	}
	if vers, err := svc.ListVersions(t.Context(), other, "ws-1", created.ID); err != nil || len(vers) != 1 {
		t.Fatalf("ListVersions = %d, err=%v", len(vers), err)
	}
	if err := svc.DeleteAgent(t.Context(), other, "ws-1", created.ID); !errors.Is(err, autopilot.ErrForbidden) {
		t.Fatalf("expected member delete ErrForbidden, got %v", err)
	}
	if err := svc.DeleteAgent(t.Context(), admin, "ws-1", created.ID); err != nil {
		t.Fatalf("admin delete err = %v", err)
	}
	if _, err := svc.GetAgent(t.Context(), admin, "ws-1", created.ID); !errors.Is(err, autopilot.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestSessionCreationAndEventTurns(t *testing.T) {
	now := time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)
	orch := newFakeOrch()
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: orch, DefaultClusterID: "e2b-pool", Now: func() time.Time { return now },
	}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)
	agent, err := svc.SaveAgent(t.Context(), owner, validAgent("ws-1"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSession(t.Context(), "ws-1", "triage-bot", "u-owner", autopilot.CreateSessionInput{InitialMessage: "hi"}); !errors.Is(err, autopilot.ErrUnpublished) {
		t.Fatalf("expected ErrUnpublished, got %v", err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	sess, err := svc.CreateSession(t.Context(), "ws-1", "triage-bot", "u-owner", autopilot.CreateSessionInput{InitialMessage: "check logs"})
	if err != nil || sess.Status != "idle_warm" || sess.AgentVersion != 1 {
		t.Fatalf("CreateSession = %+v, err=%v", sess, err)
	}
	if orch.lastSubmitted.ClusterID != "e2b-pool" || orch.lastSubmitted.Domain != managed.DomainSession {
		t.Fatalf("unexpected spec: %+v", orch.lastSubmitted)
	}
	sess2, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{Type: "user.message", Text: "next step"})
	if err != nil || sess2.TurnCount != 2 || sess2.Status != string(managed.StateRunning) {
		t.Fatalf("PostSessionEvent user.message = %+v, err=%v", sess2, err)
	}
	_, events, err := svc.GetSession(t.Context(), "ws-1", sess.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("GetSession events = %d, err=%v", len(events), err)
	}
}

func TestSessionApprovalTerminateSubscribeAndErrors(t *testing.T) {
	orch := newFakeOrch()
	svc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Orch: orch}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)
	agent, _ := svc.SaveAgent(t.Context(), owner, validAgent("ws-1"), 0)
	_, _ = svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID)
	sess, err := svc.CreateSession(t.Context(), "ws-1", "triage-bot", "u-owner", autopilot.CreateSessionInput{InitialMessage: "go"})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := svc.SubscribeSession(t.Context(), "ws-1", sess.ID, 0)
	if err != nil {
		t.Fatalf("SubscribeSession err=%v", err)
	}
	defer sub.Cancel()

	approved := true
	orch.resolveWon = false
	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{
		Type: "tool.approval", ApprovalID: "ap-1", Approved: &approved,
	}); !errors.Is(err, autopilot.ErrConflict) {
		t.Fatalf("expected conflict on stale waitRev, got %v", err)
	}
	orch.resolveWon = true
	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{
		Type: "tool.approval", ApprovalID: "ap-1", Approved: &approved, Reason: "safe",
	}); err != nil {
		t.Fatalf("tool.approval err=%v", err)
	}
	term, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{
		Type: "session.terminate",
	})
	if err != nil || term.Status != string(managed.StateCanceled) {
		t.Fatalf("terminate = %+v, err=%v", term, err)
	}
	orch.appendErr = managed.ErrSessionBusy
	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{
		Type: "user.message", Text: "busy",
	}); !errors.Is(err, autopilot.ErrConflict) {
		t.Fatalf("expected ErrConflict for ErrSessionBusy, got %v", err)
	}
	orch.appendErr = nil
	if sessions, err := svc.ListSessions(t.Context(), "ws-1", agent.ID); err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %d, err=%v", len(sessions), err)
	}
	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{Type: "unknown"}); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on unknown event type, got %v", err)
	}
	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{Type: "user.message"}); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on empty text, got %v", err)
	}
	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{Type: "tool.approval"}); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on incomplete tool.approval, got %v", err)
	}
}

func TestResolveClusterAndPromptProjections(t *testing.T) {
	orch := newFakeOrch()
	svc := &autopilot.Service{
		Store:          autopilot.NewMemoryStore(),
		Orch:           orch,
		ResolveCluster: func(context.Context, string) (string, error) { return "custom-cluster", nil },
	}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)
	agent, err := svc.SaveAgent(t.Context(), owner, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Slug: "helper", Name: "Helper", Responsibility: "Triage tickets",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID)
	sess, err := svc.CreateSession(t.Context(), "ws-1", "helper", "u-owner", autopilot.CreateSessionInput{AgentVersion: 1, InitialMessage: "start"})
	if err != nil || orch.lastSubmitted.ClusterID != "custom-cluster" {
		t.Fatalf("CreateSession = %+v, cluster=%q, err=%v", sess, orch.lastSubmitted.ClusterID, err)
	}
	rec := orch.runs["ws-1:"+sess.ManagedRunID]
	rec.WaitKind = managed.WaitKindApproval
	rec.PendingApproval = &managed.ToolApprovalRequest{ApprovalID: "ap-2", ToolName: "bash"}
	orch.runs["ws-1:"+sess.ManagedRunID] = rec
	got, _, err := svc.GetSession(t.Context(), "ws-1", sess.ID)
	if err != nil || got.Status != "waiting_approval" || got.PendingApproval == nil {
		t.Fatalf("GetSession waiting_approval = %+v, err=%v", got, err)
	}
}

func TestAutoAgentIDEnvironmentImageAndIMBindings(t *testing.T) {
	now := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
	orch := newFakeOrch()
	svc := &autopilot.Service{
		Store:    autopilot.NewMemoryStore(),
		Orch:     orch,
		IMCipher: testIMCipher{},
		ResolveEnvironmentImage: func(_ context.Context, _, envID string) (string, string, error) {
			if envID == "env-ops" {
				return "img-ops-19", "sha256:4b1e7c", nil
			}
			return "", "", nil
		},
		Now: func() time.Time { return now },
	}
	admin := memberPrincipal("u-admin", "ws-1", iam.WorkspaceAdmin)
	saved, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID:   "ws-1",
		Name:          "自动标识助手",
		EnvironmentID: "env-ops",
		SourceMode:    autopilot.SourceModeDirect,
	}, 0)
	if err != nil || !strings.HasPrefix(saved.ID, "ma_") || saved.Slug != saved.ID {
		t.Fatalf("expected auto ma_ ID and slug, got %+v err=%v", saved, err)
	}

	if _, err := svc.BindIMChannel(t.Context(), admin, "ws-1", saved.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A07KM28PQ1R", "botToken": "bad-prefix", "signingSecret": "sec"},
	}); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on invalid slack botToken prefix, got %v", err)
	}

	bound, err := svc.BindIMChannel(t.Context(), admin, "ws-1", saved.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A07KM28PQ1R", "botToken": "xoxb-secret-token", "signingSecret": "sec-secret"},
	})
	if err != nil || !bound.Channels.IMEnabled || len(bound.Channels.IMBindings) != 1 || bound.Channels.IMBindings[0].AppID != "A07KM28PQ1R" || strings.Contains(bound.Channels.IMBindings[0].MaskedAppID, "xoxb-") {
		t.Fatalf("BindIMChannel = %+v err=%v", bound.Channels, err)
	}

	if _, err := svc.PublishAgent(t.Context(), admin, "ws-1", saved.ID); err != nil {
		t.Fatalf("PublishAgent = %v", err)
	}
	sess, err := svc.CreateSession(t.Context(), "ws-1", saved.ID, "u-admin", autopilot.CreateSessionInput{})
	if err != nil || sess.EnvironmentID != "env-ops" || sess.ImageDigest != "sha256:4b1e7c" {
		t.Fatalf("CreateSession = %+v err=%v", sess, err)
	}
	if orch.lastSubmitted.TemplateKey != "img-ops-19" || orch.lastSubmitted.ImageDigest != "sha256:4b1e7c" {
		t.Fatalf("RunSpec image = (%q, %q)", orch.lastSubmitted.TemplateKey, orch.lastSubmitted.ImageDigest)
	}
}

func TestSessionExecutionDefaultsAndModelResolution(t *testing.T) {
	orch := newFakeOrch()
	svc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Orch: orch}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)

	agent, err := svc.SaveAgent(t.Context(), owner, validAgent("ws-1"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSession(t.Context(), "ws-1", agent.ID, "u-owner", autopilot.CreateSessionInput{InitialMessage: "hello"}); err != nil {
		t.Fatalf("CreateSession without resolver err = %v", err)
	}
	node := orch.lastSubmitted.Nodes[0]
	if node.RuntimeID != agentruntime.DefaultTaskRuntimeID || node.Model.RuntimeID != agentruntime.DefaultTaskRuntimeID || node.WorkDir != "/workspace/session" || node.Model.Instructions != agent.Instructions {
		t.Fatalf("unexpected default session node = %+v", node)
	}

	var gotRef string
	svc.ResolveSessionModel = func(_ context.Context, _ string, modelRef string) (string, managed.ModelSpec, error) {
		gotRef = modelRef
		return "", managed.ModelSpec{
			ModelID:  "gpt-5",
			BaseURL:  "https://gw.example.com/v1",
			Protocol: agentruntime.ProtocolOpenAIResponses,
			APIKey:   "sk-session",
		}, nil
	}
	a2, err := svc.SaveAgent(t.Context(), owner, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Codex Bot", Model: "gpt-5", Responsibility: "Handle ops",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", a2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSession(t.Context(), "ws-1", a2.ID, "u-owner", autopilot.CreateSessionInput{}); err != nil {
		t.Fatalf("CreateSession with resolver err = %v", err)
	}
	node = orch.lastSubmitted.Nodes[0]
	if gotRef != "gpt-5" || node.RuntimeID != "codex" || node.Model.RuntimeID != "codex" || node.Model.APIKeyEnv != "FUSION_MODEL_API_KEY" || node.Model.Instructions != "Handle ops" {
		t.Fatalf("unexpected resolved session node = %+v", node)
	}

	svc.ResolveSessionModel = func(context.Context, string, string) (string, managed.ModelSpec, error) {
		return "", managed.ModelSpec{}, autopilot.ErrInvalid
	}
	beforeCount := len(orch.runs)
	if _, err := svc.CreateSession(t.Context(), "ws-1", a2.ID, "u-owner", autopilot.CreateSessionInput{}); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("expected ErrInvalid, got %v", err)
	}
	if len(orch.runs) != beforeCount {
		t.Fatalf("expected SubmitSession not to be called on model error")
	}
}

func TestSessionProjectsAgentNameSummaryTraceAndUsage(t *testing.T) {
	orch := newFakeOrch()
	svc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Orch: orch}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)

	agent, err := svc.SaveAgent(t.Context(), owner, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "线上值守助手", Model: "claude-sonnet-4", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	sess, err := svc.CreateSession(t.Context(), "ws-1", agent.ID, "u-owner", autopilot.CreateSessionInput{
		InitialMessage: "排查 checkout-api 502 告警",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sess.AgentName != "线上值守助手" || sess.Summary != "排查 checkout-api 502 告警" || sess.Model != "claude-sonnet-4" {
		t.Fatalf("CreateSession projection = %+v", sess)
	}

	rec := orch.runs["ws-1:"+sess.ManagedRunID]
	rec.ActiveElapsedMs = 3400
	rec.Result.TraceParent = "00-11112222333344445555666677778888-9999aaaabbbbcccc-01"
	rec.Result.Nodes = map[string]managed.NodeResult{
		"agent": {Usage: managed.ModelUsage{InputTokens: 420, OutputTokens: 150, CacheReadTokens: 900, CacheWriteTokens: 40}},
	}
	orch.runs["ws-1:"+sess.ManagedRunID] = rec

	got, _, err := svc.GetSession(t.Context(), "ws-1", sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TraceID != "11112222333344445555666677778888" || got.InputTokens != 420 || got.CacheReadTokens != 900 || got.ActiveElapsedMs != 3400 {
		t.Fatalf("GetSession telemetry = %+v", got)
	}
}

func TestSessionProjectsAndPersistsAssistantMessagesAcrossTurns(t *testing.T) {
	store := autopilot.NewMemoryStore()
	orch := newFakeOrch()
	svc := &autopilot.Service{Store: store, Orch: orch}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)

	agent, err := svc.SaveAgent(t.Context(), owner, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "回复投影助手", Model: "claude-sonnet-4", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	sess, err := svc.CreateSession(t.Context(), "ws-1", agent.ID, "u-owner", autopilot.CreateSessionInput{
		InitialMessage: "请仅回复 OK 两个字母",
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := orch.runs["ws-1:"+sess.ManagedRunID]
	rec.State = managed.StateWaiting
	rec.WaitKind = managed.WaitKindIdleWarm
	rec.Result.TurnCount = 1
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: "OK"}}
	orch.runs["ws-1:"+sess.ManagedRunID] = rec

	got, events, err := svc.GetSession(t.Context(), "ws-1", sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "idle_warm" || len(events) != 2 || events[0].Kind != "user.message" || events[1].Kind != "assistant.message" || events[1].Seq != 2 || !strings.Contains(string(events[1].Payload), `"text":"OK"`) {
		t.Fatalf("turn 1 GetSession events = %+v, session = %+v", events, got)
	}

	if _, err := svc.PostSessionEvent(t.Context(), "ws-1", sess.ID, "u-owner", autopilot.PostEventInput{Type: "user.message", Text: "第二问"}); err != nil {
		t.Fatal(err)
	}
	persisted, err := store.ListEvents(t.Context(), "ws-1", sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 3 || persisted[1].Kind != "assistant.message" || !strings.Contains(string(persisted[1].Payload), `"text":"OK"`) || persisted[2].Kind != "user.message" {
		t.Fatalf("turn 1 assistant event was not persisted before turn 2: %+v", persisted)
	}

	rec = orch.runs["ws-1:"+sess.ManagedRunID]
	rec.State = managed.StateWaiting
	rec.WaitKind = managed.WaitKindIdleWarm
	rec.Result.TurnCount = 2
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: "第二答"}}
	orch.runs["ws-1:"+sess.ManagedRunID] = rec

	_, events, err = svc.GetSession(t.Context(), "ws-1", sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 || events[0].Kind != "user.message" || events[1].Kind != "assistant.message" || events[2].Kind != "user.message" || events[3].Kind != "assistant.message" || events[3].Seq != 4 || !strings.Contains(string(events[3].Payload), `"text":"第二答"`) {
		t.Fatalf("turn 2 GetSession events = %+v", events)
	}
}
