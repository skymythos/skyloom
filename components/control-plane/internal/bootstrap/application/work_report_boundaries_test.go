package application

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestCoreWorkToolsKeepRequirementAuthorityAndRejectClaimedTestEvidence(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	ctx := identity.WithPrincipal(t.Context(), f.owner)
	call := func(name, raw string) (json.RawMessage, error) {
		root, err := f.bridge.auto.repo.GetRoot(ctx, f.root.ID)
		if err != nil {
			return nil, err
		}
		return f.bridge.executeCoreWorkTool(ctx, f.owner, root, "turn", agentruntime.RuntimeToolCall{Name: name, Arguments: json.RawMessage(raw)})
	}
	if _, err := call("skymythos_work_status__v1", `{}`); err != nil {
		t.Fatal(err)
	}
	if _, err := call("skymythos_work_change__v1", `{"commandId":"change","expectedRequirementRevision":1,"change":"增加方案 C"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := call("skymythos_work_delivery__v1", `{"expectedRequirementRevision":2,"artifactDigest":"fixed-report","tested":false}`); err != nil {
		t.Fatal(err)
	}
	if _, err := call("skymythos_work_review__v1", `{"delegationId":"main-note","requirementRevision":2,"artifactDigest":"fixed-report","conclusion":"尚未测试","tested":false}`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct{ name, raw string }{
		{"skymythos_work_review__v1", `{"delegationId":"invented","requirementRevision":2,"artifactDigest":"fixed-report","conclusion":"claimed","tested":true}`},
		{"skymythos_work_replace_member__v1", `{"agentId":""}`},
		{"skymythos_work_retire_member__v1", `{"sessionId":"invented","expectedSetRevision":1}`},
		{"unknown", `{}`},
	} {
		if _, err := call(q.name, q.raw); err == nil {
			t.Fatalf("invented authority accepted: %s", q.name)
		}
	}
}

func TestReportScopeDoesNotAllowAnotherOwnerConversationOrSource(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	ctx := identity.WithPrincipal(t.Context(), f.owner)
	scope, err := f.reports.scope(ctx, f.owner, f.root)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.reports.authorize(t.Context(), scope); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = f.reports.scope(ctx, identity.Principal{SubjectID: "another"}, f.root); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
	altered := scope
	altered.InvocationID = "another-message"
	if err = f.reports.authorize(ctx, altered); !errors.Is(err, nativereport.ErrConflict) {
		t.Fatal(err)
	}
	if _, _, err = f.reports.source(ctx, "untrusted-execution"); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = f.bridge.auto.ListWorks(ctx, f.owner, nativereport.ListQuery{WorkspaceID: "workspace", Page: 0, Size: 10}); !errors.Is(err, nativereport.ErrInvalid) {
		t.Fatal(err)
	}
	for _, name := range []string{"skymythos_work_start__v1", "skymythos_work_report__v1", "skymythos_work_report_status__v1", "unknown"} {
		_, err = f.bridge.executeReportTool(ctx, f.owner, "workspace", "another-conversation", "turn", agentruntime.RuntimeToolCall{Name: name, Arguments: json.RawMessage(`!`)})
		if err == nil {
			t.Fatalf("malformed request accepted: %s", name)
		}
	}
	if f.nativeCreates.Load() != 0 {
		t.Fatal("rejected caller created a native document")
	}
}

func TestReportFailureCodesRemainFiniteAndSecretFree(t *testing.T) {
	t.Parallel()
	for _, err := range []error{nativereport.ErrPermission, nativereport.ErrForbidden, nativereport.ErrCapabilities, nativereport.ErrDocumentSize} {
		raw, resultErr := reportToolResult(nativereport.Version{ID: "known-report", State: "generated", FailureCode: "report.connection_unavailable"}, err)
		if resultErr != nil || !json.Valid(raw) {
			t.Fatalf("failure lost report: %v", resultErr)
		}
	}
	if _, err := reportToolResult(nativereport.Version{}, collaborationrun.ErrForbidden); err == nil {
		t.Fatal("unknown report fabricated")
	}
}

func TestCancelledWorkStopsNativeDocumentSideEffects(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	ctx := identity.WithPrincipal(t.Context(), f.owner)
	scope, err := f.reports.scope(ctx, f.owner, f.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.bridge.auto.service.CancelRoot(ctx, f.owner, f.root.ID, "owner requested cancellation"); err != nil {
		t.Fatal(err)
	}
	if err = f.reports.authorize(ctx, scope); !errors.Is(err, nativereport.ErrForbidden) {
		t.Fatalf("cancelled work can still publish: %v", err)
	}
	if f.nativeCreates.Load() != 0 {
		t.Fatal("cancel started native document creation")
	}
}

func TestReportStartupMigratesAndAttachesTheNativeBoundary(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	startup := foundation{opts: &Options{}, stores: &infra{postgresPool: f.reports.store.Pool}}
	var services services
	services.knowledge.groupChat = f.reports.groups
	if err := configureWorkReports(t.Context(), startup, services, f.bridge.auto, f.reports.sourceAuthority); err != nil {
		t.Fatal(err)
	}
	if f.bridge.auto.reports == nil {
		t.Fatal("native report tools were not attached")
	}
	if f.bridge.auto.reports.gateway != nil || f.bridge.auto.reports.environments != nil {
		t.Fatal("absent environment configuration was installed as a typed nil dependency")
	}
}
