package application

import (
	"context"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func workDeliveryAuthority(current func() *roleAutoRuntime) func(context.Context, iam.Principal, groups.Delivery) error {
	return func(ctx context.Context, p iam.Principal, d groups.Delivery) error {
		if d.Publication == nil {
			return nil
		}
		a := current()
		if a == nil || a.reports == nil {
			return groups.ErrWaitingContext
		}
		return a.reports.authorizeDelivery(ctx, p, d)
	}
}

// authorizeDelivery 在外部副作用前复验原安装和真实发起人；入 outbox 不授予永久发布权。
func (r *workReports) authorizeDelivery(ctx context.Context, p iam.Principal, d groups.Delivery) error {
	ref := d.Publication
	if ref == nil {
		return nil
	}
	if ref.RootID == "" || ref.ID == "" {
		return groups.ErrInvalid
	}
	scope, err := r.publicationScope(ctx, p, ref)
	if err != nil {
		return err
	}
	if !publicationRoute(scope, p, d) {
		return groups.ErrForbidden
	}
	return nil
}

func (r *workReports) publicationScope(ctx context.Context, p iam.Principal, ref *groups.Publication) (nativereport.Scope, error) {
	switch ref.Kind {
	case "report":
		return r.reportDeliveryScope(ctx, ref)
	case "card":
		return r.cardDeliveryScope(ctx, p, ref)
	default:
		return nativereport.Scope{}, groups.ErrInvalid
	}
}

func (r *workReports) reportDeliveryScope(ctx context.Context, ref *groups.Publication) (nativereport.Scope, error) {
	v, err := r.store.Get(ctx, ref.ID)
	if err != nil {
		return v.Scope, err
	}
	if v.Scope.RootID != ref.RootID {
		return v.Scope, groups.ErrForbidden
	}
	return v.Scope, r.authorize(ctx, v.Scope)
}

func (r *workReports) cardDeliveryScope(ctx context.Context, p iam.Principal, ref *groups.Publication) (nativereport.Scope, error) {
	if ref.ID != ref.RootID {
		return nativereport.Scope{}, groups.ErrForbidden
	}
	root, err := r.auto.repo.GetRoot(ctx, ref.RootID)
	if err != nil {
		return nativereport.Scope{}, err
	}
	scope, err := r.scope(ctx, p, root)
	if err != nil {
		return scope, err
	}
	return scope, r.authorizeSource(ctx, scope)
}

func publicationRoute(s nativereport.Scope, p iam.Principal, d groups.Delivery) bool {
	return s.OwnerID == p.SubjectID && s.GroupID == d.GroupChatID && s.TopicID == d.TopicID && s.Provider == d.Channel.Provider && s.InstallationID == d.Channel.InstallationID && s.ExternalChatID == d.Channel.ExternalGroupID
}
