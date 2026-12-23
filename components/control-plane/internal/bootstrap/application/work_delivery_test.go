package application

import (
	"testing"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
)

func TestWorkDeliveryRechecksInvokerAfterTheCardWasQueued(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	if err := f.reports.store.Title(t.Context(), f.root.ID, "调研"); err != nil {
		t.Fatal(err)
	}
	if err := f.reports.projectCard(f.context(), f.owner, f.root); err != nil {
		t.Fatal(err)
	}
	b := newGroupChatIM(f.reports.groups, groupIMIdentityFixture{f.owner}, groupIMAllowlist(true))
	b.installationID = "installation"
	b.deliveryAuthority = workDeliveryAuthority(func() *roleAutoRuntime { return f.reports.auto })
	sender := &groupIMReplyFixture{store: groupChatReplyStore{groups: f.reports.groups}}
	c := larkChannelBootstrap{Provider: "lark", TenantID: "tenant"}
	f.allowed.Store(false)
	if err := b.deliverPending(f.context(), c, sender); err == nil || sender.calls != 0 {
		t.Fatal("revoked invoker published queued card", sender.calls, err)
	}
	items, err := f.reports.groups.Outbox(t.Context(), 100)
	if err != nil || len(items) != 1 || items[0].State != "pending" || items[0].Publication.RootID != f.root.ID {
		t.Fatal(items, err)
	}
	f.allowed.Store(true)
	if err = b.deliverPending(f.context(), c, sender); err != nil || sender.calls != 1 {
		t.Fatal(sender.calls, err)
	}
}

func TestNativeReportDeliveryRejectsChangedWorkAndGroupRoute(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	scope, err := f.reports.scope(f.context(), f.owner, f.root)
	if err != nil {
		t.Fatal(err)
	}
	input := nativereport.Input{CommandID: "report", Title: "调研", Summary: "公开结论", Markdown: "# 报告", Connection: nativereport.Connection{AssetID: "lark-mcp", Version: "1", EnvironmentID: "default"}}
	v, err := f.reports.service().Publish(f.context(), scope, input)
	if err != nil {
		t.Fatal(err)
	}
	items, err := f.reports.groups.Outbox(t.Context(), 100)
	if err != nil || len(items) != 1 || items[0].Publication.ID != v.ID {
		t.Fatal(items, err)
	}
	d := items[0]
	if err = f.reports.authorizeDelivery(f.context(), f.owner, d); err != nil {
		t.Fatal(err)
	}
	d.Channel.ExternalGroupID = "different-group"
	if err = f.reports.authorizeDelivery(f.context(), f.owner, d); err == nil {
		t.Fatal("changed group accepted")
	}
	d = items[0]
	d.Publication.RootID = "different-work"
	if err = f.reports.authorizeDelivery(f.context(), f.owner, d); err == nil {
		t.Fatal("changed Work accepted")
	}
	d.Publication = &groups.Publication{RootID: f.root.ID, Kind: "invalid", ID: v.ID}
	if err = f.reports.authorizeDelivery(f.context(), f.owner, d); err == nil {
		t.Fatal("invalid publication accepted")
	}
	d.Publication = &groups.Publication{RootID: "", Kind: "report", ID: v.ID}
	if err = f.reports.authorizeDelivery(f.context(), f.owner, d); err == nil {
		t.Fatal("unowned publication accepted")
	}
	f.allowed.Store(false)
	d = items[0]
	d.Publication = &groups.Publication{RootID: f.root.ID, Kind: "report", ID: v.ID}
	if err = f.reports.authorizeDelivery(f.context(), f.owner, d); err == nil {
		t.Fatal("revoked invoker released report")
	}
}

func TestPublicationGuardKeepsOrdinaryRepliesAndFailsClosedWithoutRuntime(t *testing.T) {
	t.Parallel()
	f := newReportIntegration(t)
	guard := workDeliveryAuthority(func() *roleAutoRuntime { return nil })
	if err := guard(f.context(), f.owner, groups.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if err := guard(f.context(), f.owner, groups.Delivery{Publication: &groups.Publication{RootID: "work", Kind: "card", ID: "work"}}); err == nil {
		t.Fatal("missing runtime released work card")
	}
	if err := f.reports.authorizeDelivery(f.context(), f.owner, groups.Delivery{}); err != nil {
		t.Fatal(err)
	}
}
