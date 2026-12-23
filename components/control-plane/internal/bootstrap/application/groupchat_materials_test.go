package application

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

type materialChat struct {
	materialEditorFake
	*executionChatFixture
	uploads []workspace.FileEditRequest
	owner   string
}

func TestMaterialImporterAndLimitNoticeRespectCurrentAuthority(t *testing.T) {
	t.Parallel()
	x := groupChatExecution{}
	if err := x.importMaterialFiles(t.Context(), iam.Principal{}, groupmaterials.Scope{}, gc.MaterialInput{}); err != nil {
		t.Fatal(err)
	}
	if err := x.importMaterialFiles(t.Context(), iam.Principal{}, groupmaterials.Scope{}, gc.MaterialInput{Materials: []gc.Material{{}}}); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	b := &groupChatIM{}
	j := groups.Invocation{WorkspaceID: "ws", Source: groups.InvocationSource{AppID: "app", TenantID: "tenant"}}
	ctx := context.WithValue(t.Context(), groupExecutionAuthorityKey{}, groupExecutionAuthority(func(context.Context, string) error { return groups.ErrForbidden }))
	if _, err := b.materialFetcher(larkChannelBootstrap{}, j)(ctx, gc.Attachment{}); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal("download after revocation", err)
	}
	if _, err := b.materialFetcher(larkChannelBootstrap{AppID: "app", TenantID: "tenant", Issuer: "https://invalid.test"}, j)(t.Context(), gc.Attachment{}); err == nil {
		t.Fatal("invalid region accepted")
	}
	if _, err := b.downloadConfiguration(t.Context(), larkChannelBootstrap{AppID: "app", TenantID: "tenant"}, j); err != nil {
		t.Fatal(err)
	}
	if err := groupExecutionError(groupmaterials.ErrLimit); !errors.Is(err, groups.ErrInvalid) || !errors.Is(err, groupmaterials.ErrLimit) {
		t.Fatal(err)
	}
	b, group, p, c := groupIMFixture(t)
	j = groups.Invocation{ID: "limit-notice", GroupID: group.ID, TopicID: group.TopicID, EmployeeID: "employee", Source: groups.InvocationSource{Provider: c.Provider, InstallationID: b.installation(c), ExternalGroupID: "im-group"}}
	gate := func(context.Context, groups.Invocation) (iam.Principal, error) { return p, nil }
	if err := b.materialLimitNotice(t.Context(), j, gate); err != nil {
		t.Fatal(err)
	}
	if err := b.materialLimitNotice(t.Context(), j, gate); err != nil {
		t.Fatal("notice replay", err)
	}
	if err := b.materialLimitNotice(t.Context(), j, func(context.Context, groups.Invocation) (iam.Principal, error) { return p, groups.ErrForbidden }); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestWorkToolsBindFixedMaterialSourcesAndRecheckTheirInstallation(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	s := &groupmaterials.Service{Pool: f.reports.store.Pool, Bodies: f.reports.bodies}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.reports.materials = s
	f.reports.inspectMaterial = func(context.Context, groups.Invocation, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound", nil
	}
	s.SourceCheck = func(context.Context, gc.Attachment) (string, error) {
		return "https://applink.larksuite.com/client/message/open?message_id=om-unbound", nil
	}
	var execution string
	if err := s.Pool.QueryRow(t.Context(), `SELECT id FROM fusion_group_executions WHERE turn_id='turn'`).Scan(&execution); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	z := zip.NewWriter(&body)
	w, _ := z.Create("word/document.xml")
	_, _ = w.Write([]byte("<document><p><t>Plan A costs 1200 USD</t></p></document>"))
	_ = z.Close()
	a := gc.Attachment{ID: strings.Repeat("a", 64), Name: "方案.docx", Kind: "file", MessageID: "om-unbound", ResourceKey: "file-x"}
	snap := gc.Snapshot{SnapshotID: "snapshot", Messages: []gc.Event{{Seq: 1, ExternalAuthor: &gc.ExternalAuthor{Provider: "lark", Subject: "unbound"}, Attachments: []gc.Attachment{a}}}}
	input, err := s.Prepare(t.Context(), groupmaterials.Scope{ExecutionID: execution, OwnerID: f.owner.SubjectID, WorkspaceID: "workspace", ConversationID: "conv"}, snap, func(context.Context, gc.Attachment) ([]byte, error) { return body.Bytes(), nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx := iam.WithPrincipal(t.Context(), f.owner)
	if _, err = f.bridge.startWork(ctx, f.owner, "workspace", "conv", "turn", json.RawMessage(`{"title":"附件联合调研"}`)); err != nil {
		t.Fatal(err)
	}
	q := nativereport.Input{CommandID: "material-report", Title: "报告", Summary: "推荐 A", Markdown: "# 报告\n价格来自 Word 段落 1 [[C1]]", Citations: []gc.MaterialCitation{{ID: "C1", MaterialID: a.ID, Location: "Word 段落 1"}}, Connection: nativereport.Connection{AssetID: "lark-mcp", Version: "1", EnvironmentID: "default"}}
	raw, _ := json.Marshal(q)
	result, err := f.bridge.publishWorkReport(ctx, f.owner, "workspace", "conv", "turn", raw)
	if err != nil {
		t.Fatal(err)
	}
	var report nativereport.Version
	if json.Unmarshal(result, &report) != nil || report.Materials == nil || report.Materials.InputID != input.ID {
		t.Fatalf("%s", result)
	}
	work, err := f.reports.store.GetWork(t.Context(), f.root.ID)
	if err != nil || work.Materials.InputID != report.Materials.InputID || work.Report.Materials.Sources[0].Locations[0] != "Word 段落 1" {
		t.Fatalf("%+v %v", work, err)
	}
	report, err = f.reports.store.Get(ctx, report.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.reports.authorizeMaterialSource(ctx, report.Scope); err != nil {
		t.Fatal(err)
	}
	changed := report.Scope
	changed.MaterialDigest = "wrong"
	if err = f.reports.authorizeMaterialSource(ctx, changed); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatal(err)
	}
	f.allowed.Store(false)
	if err = f.reports.authorizeMaterialSource(ctx, report.Scope); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal("cached input inherited revoked installation", err)
	}
}

func (c *materialChat) ImportConversationMaterial(ctx context.Context, p iam.Principal, q material.ImportRequest) (material.ImportResult, error) {
	c.owner = p.SubjectID
	c.uploads = append(c.uploads, workspace.FileEditRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, Scope: string(workspace.ScopeInputs), ContentBase64: q.ContentBase64})
	return c.materialEditorFake.ImportConversationMaterial(ctx, p, q)
}

func TestLarkUnboundAttachmentEntersInitiatorTurnAndOwnedRunner(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	f.x.materials = &groupmaterials.Service{Pool: store.pool, Bodies: store.bodies}
	if err := f.x.materials.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	channel := groups.Channel{Provider: "lark", InstallationID: "install", ExternalGroupID: "external", NamespaceID: groups.ChannelNamespace("lark", "org", "tenant")}
	if err := f.service.BindChannel(t.Context(), f.p, f.g.ID, channel); err != nil {
		t.Fatal(err)
	}
	a := gc.Attachment{ID: strings.Repeat("a", 64), MessageID: "om-unbound", ResourceKey: "file-x", Kind: "file", Name: "plan.docx"}
	if _, err := f.service.Collect(t.Context(), groups.CollectRequest{Channel: channel, Author: gc.ExternalAuthor{Provider: "lark", TenantID: "tenant", AppID: "app", Subject: "unbound-member"}, ExternalMessageID: a.MessageID, Text: "[群附件消息]", Attachments: []gc.Attachment{a}}); err != nil {
		t.Fatal(err)
	}
	snap, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	f.q.SnapshotID, f.q.CutoffSeq = snap.SnapshotID, snap.CutoffSeq
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	w, _ := z.Create("word/document.xml")
	_, _ = w.Write([]byte("<document><p><t>Plan A costs 1200 USD</t></p></document>"))
	_ = z.Close()
	c := &materialChat{executionChatFixture: f.chats}
	f.x.chat = c
	ctx := context.WithValue(t.Context(), materialFetcherKey{}, groupmaterials.Fetch(func(context.Context, gc.Attachment) ([]byte, error) { return raw.Bytes(), nil }))
	if _, err = f.x.Execute(ctx, f.p, "materials", f.q); err != nil {
		t.Fatal(err)
	}
	text := f.chats.submitted[0].Text
	if !strings.Contains(text, "1200 USD") || !strings.Contains(text, "lark:unbound-member") || !strings.Contains(text, "Word 段落 1") || !strings.Contains(text, "runtimePath") {
		t.Fatal(text)
	}
	if len(c.uploads) != 1 || c.owner != f.p.SubjectID || c.uploads[0].ConversationID != f.q.ConversationID || c.uploads[0].Scope != string(workspace.ScopeInputs) {
		t.Fatalf("%+v", c)
	}
	body, err := base64.StdEncoding.DecodeString(c.uploads[0].ContentBase64)
	if err != nil || gc.Digest(body) != gc.Digest(raw.Bytes()) {
		t.Fatal("different original input", err)
	}
	for _, caller := range f.employees.callers {
		if caller != "owner" {
			t.Fatal("used uploader identity", caller)
		}
	}
}

func TestAttachmentDownloadConfigurationAndProjectionFailClosed(t *testing.T) {
	t.Parallel()
	b := &groupChatIM{}
	j := groups.Invocation{WorkspaceID: "ws", Source: groups.InvocationSource{AppID: "app", TenantID: "tenant"}}
	if _, err := b.downloadConfiguration(t.Context(), larkChannelBootstrap{AppID: "other", TenantID: "tenant"}, j); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
	b.materialConfig = func(context.Context, groups.Invocation) (larkChannelBootstrap, error) {
		return larkChannelBootstrap{}, groups.ErrForbidden
	}
	if _, err := b.materialFetcher(larkChannelBootstrap{}, j)(t.Context(), gc.Attachment{}); !errors.Is(err, groups.ErrForbidden) {
		t.Fatal(err)
	}
	x := groupChatExecution{}
	if _, err := x.materialInput(t.Context(), iam.Principal{}, "", "", "", gc.Snapshot{Messages: []gc.Event{{Attachments: []gc.Attachment{{ID: "input"}}}}}); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	if _, err := x.materialInput(t.Context(), iam.Principal{}, "", "", "", gc.Snapshot{}); err != nil {
		t.Fatal(err)
	}
	s := &gc.MaterialSummary{Total: 2, Ready: 1, Failed: 1, Sources: []gc.MaterialSource{{ID: "failed", FailureCode: "source_unavailable"}}}
	if !strings.Contains(workMaterialText(s), "失败 1") || !strings.Contains(workMaterialText(s), "原消息附件无权限或已不可用") || workMaterialText(nil) != "" {
		t.Fatal("material state missing")
	}
}
