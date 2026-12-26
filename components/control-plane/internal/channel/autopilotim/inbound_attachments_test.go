package autopilotim

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

type stubAttachmentIdentityResolver struct{}

func (stubAttachmentIdentityResolver) ResolvePrincipalByUnionID(context.Context, string, string, string) (iam.Principal, error) {
	return iam.Principal{
		SubjectID:    "user-1",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-1"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
	}, nil
}

func stampRoleEvent(conn autopilot.IMConnection, ev imgateway.InboundEvent) imgateway.InboundEvent {
	ev.ConnectionID = conn.ID
	ev.ManagedAgentID = conn.AgentID
	ev.ExternalScope = conn.ExternalScope
	ev.ReceiverExternalBotID = conn.ExternalBotID
	ev.BindingGeneration = 1
	ev.SenderKind = imgateway.SenderKindUser
	ev.SenderUnionID = "on-1"
	ev.SenderTenantKey = conn.ExternalScope
	return ev
}

func makeAttachmentTestBridge(t *testing.T, dl AttachmentDownloader, hooks GroupCollaborationHooks) (*Bridge, *autopilot.MemoryStore, *managed.MemoryStore, *transcriptstore.MemoryBlobSink, autopilot.IMConnection) {
	t.Helper()
	apStore := autopilot.NewMemoryStore()
	mStore := managed.NewMemoryStore()
	blobs := transcriptstore.NewMemoryBlobSink()
	pool, err := e2bpool.NewPool()
	if err != nil {
		t.Fatal(err)
	}
	orch, err := managed.NewOrchestrator(managed.Config{Pool: pool, Store: mStore, Blobs: blobs})
	if err != nil {
		t.Fatal(err)
	}
	svc := &autopilot.Service{Store: apStore, Orch: orch}
	now := time.Now().UTC()
	agent, err := apStore.SaveAgent(t.Context(), autopilot.ManagedAgent{
		ID:          "ma-1",
		WorkspaceID: "ws-1",
		Slug:        "helper",
		Name:        "Helper",
		SourceMode:  autopilot.SourceModeDirect,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = apStore.PublishVersion(t.Context(), autopilot.ManagedAgentVersion{
		WorkspaceID: "ws-1",
		AgentID:     agent.ID,
		Digest:      "d1",
		Snapshot:    agent,
		PublishedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	conn := autopilot.IMConnection{
		ID:            "conn-1",
		WorkspaceID:   "ws-1",
		AgentID:       agent.ID,
		Provider:      "feishu",
		ExternalScope: "tenant-1",
		ExternalBotID: "bot-1",
		Enabled:       true,
	}
	b := newBridge(svc, stubAttachmentIdentityResolver{}, nil, 2*time.Second, nil, 20*time.Millisecond, nil, func() time.Time { return now })
	b.attachmentDownloader = dl
	b.setHooks(hooks)
	return b, apStore, mStore, blobs, conn
}

func TestInboundAttachmentsDownloadStageAndGuardOrder(t *testing.T) {
	t.Parallel()
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	dlCalls := 0
	dl := func(_ context.Context, _ autopilot.IMConnection, _ imgateway.InboundEvent, att gc.Attachment) ([]byte, error) {
		dlCalls++
		switch att.ResourceKey {
		case "img-ok":
			return pngBytes, nil
		case "file-big":
			return nil, larkplugin.ErrResourceLimit
		case "file-err":
			return nil, errors.New("boom")
		default:
			return bytes.Repeat([]byte("a"), 1024), nil
		}
	}
	b, apStore, mStore, blobs, conn := makeAttachmentTestBridge(t, dl, GroupCollaborationHooks{
		CheckGroupQuota: func(context.Context, autopilot.IMConnection, string, string, bool) (bool, string) {
			return false, "quota exceeded"
		},
		EvaluateGroupInbound: func(context.Context, autopilot.IMConnection, imgateway.InboundEvent, bool) (GroupInboundPolicyDecision, bool) {
			return GroupInboundPolicyDecision{GroupID: "g-1", Accept: true, AccessMode: "open"}, true
		},
	})
	defer b.Close()

	blockedEv := imgateway.InboundEvent{
		Provider:          "feishu",
		TenantID:          "tenant-1",
		ExternalChatID:    "oc-g1",
		EventID:           "ev-blocked",
		ExternalMessageID: "om-blocked",
		ExternalThreadID:  "om-blocked",
		SenderExternalID:  "ou-1",
		ChatType:          imgateway.ChatTypeGroup,
		MentionedBot:      true,
		Text:              "check",
		Attachments:       []gc.Attachment{{ID: "a1", MessageID: "om-blocked", ResourceKey: "img-ok", Name: "群图片", Kind: "image"}},
	}
	if err := b.HandleInbound(t.Context(), conn, nil, stampRoleEvent(conn, blockedEv)); err != nil {
		t.Fatal(err)
	}
	if dlCalls != 0 {
		t.Fatalf("downloader must not run before quota check, got %d calls", dlCalls)
	}

	b.setHooks(GroupCollaborationHooks{})
	directEv := imgateway.InboundEvent{
		Provider:           "feishu",
		TenantID:           "tenant-1",
		ExternalChatID:     "oc-dm",
		EventID:            "ev-dm-1",
		ExternalMessageID:  "om-dm-1",
		ExternalThreadID:   "om-dm-1",
		SenderExternalID:   "ou-1",
		ChatType:           imgateway.ChatTypeDirect,
		Text:               "请分析这些附件",
		UnsupportedContent: false,
		Payload:            []byte(`{"raw_content_type":"post","content":"{\"content\":[[{\"tag\":\"media\"}]]}"}`),
		Attachments: []gc.Attachment{
			{ID: "a1", MessageID: "om-dm-1", ResourceKey: "img-ok", Name: "群图片", Kind: "image"},
			{ID: "a2", MessageID: "om-dm-1", ResourceKey: "file-big", Name: "huge.zip", Kind: "file"},
			{ID: "a3", MessageID: "om-dm-1", ResourceKey: "file-err", Name: "broken.pdf", Kind: "file"},
		},
	}
	if err := b.HandleInbound(t.Context(), conn, nil, stampRoleEvent(conn, directEv)); err != nil {
		t.Fatal(err)
	}
	sessions, err := apStore.ListSessions(t.Context(), "ws-1", "ma-1")
	if err != nil || len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d err=%v", len(sessions), err)
	}
	run, err := mStore.GetRun(t.Context(), "ws-1", sessions[0].ManagedRunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Spec.InitialInputFiles) != 1 || run.Spec.InitialInputFiles[0].RelPath != "inputs/attachments/om-dm-1/01_image.png" {
		t.Fatalf("unexpected staged input files: %+v", run.Spec.InitialInputFiles)
	}
	prompt := run.Spec.Nodes[0].Prompt
	for _, want := range []string{
		"inputs/attachments/om-dm-1/01_image.png",
		"超过单文件 16 MiB 上限",
		"附件下载失败",
		"暂不支持该飞书媒体类型自动落盘",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	key, err := run.Spec.WorkspaceScope.ObjectKey(workspacesync.LayerInputs, "inputs/attachments/om-dm-1/01_image.png")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := blobs.GetSegment(t.Context(), key)
	if err != nil {
		t.Fatalf("expected blob stored at %s: %v", key, err)
	}
	_ = rc.Close()

	audioOnlyEv := imgateway.InboundEvent{
		Provider:           "feishu",
		TenantID:           "tenant-1",
		ExternalChatID:     "oc-dm-audio",
		EventID:            "ev-audio",
		ExternalMessageID:  "om-audio",
		ExternalThreadID:   "om-audio",
		SenderExternalID:   "ou-1",
		ChatType:           imgateway.ChatTypeDirect,
		UnsupportedContent: true,
		Payload:            []byte(`{"raw_content_type":"audio","content":"{}"}`),
	}
	if err := b.HandleInbound(t.Context(), conn, nil, stampRoleEvent(conn, audioOnlyEv)); err != nil {
		t.Fatal(err)
	}
	sessions, err = apStore.ListSessions(t.Context(), "ws-1", "ma-1")
	if err != nil || len(sessions) != 2 {
		t.Fatalf("expected audio-only message to enter session with reason, got %d sessions err=%v", len(sessions), err)
	}
}
