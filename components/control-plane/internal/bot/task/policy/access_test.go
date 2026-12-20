package taskpolicy

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type accessPrincipal struct {
	principal iam.Principal
	err       error
}

func (p accessPrincipal) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return p.principal, p.err
}

type accessOrganization struct{ err error }

func (o accessOrganization) CanUseWorkspaceOrganization(context.Context, string) error { return o.err }

func TestAccessAuthorizerUsesLiveIdentityAndClassifiesFailures(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	for _, test := range []struct {
		name                       string
		principal                  iam.Principal
		principalErr, orgErr, want error
	}{
		{name: "allowed", principal: principal},
		{name: "membership revoked", principal: iam.Principal{SubjectID: "user-a"}, want: ErrForbidden},
		{name: "disabled user", principalErr: iam.ErrAuthenticationFailed, want: ErrForbidden},
		{name: "principal outage", principalErr: errors.New("database unavailable"), want: ErrUnavailable},
		{name: "archived organization", principal: principal, orgErr: iam.ErrOrganizationInactive, want: ErrOrganizationInactive},
		{name: "organization outage", principal: principal, orgErr: errors.New("database unavailable"), want: ErrUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := AccessAuthorizer{Principals: accessPrincipal{test.principal, test.principalErr}, Organizations: accessOrganization{test.orgErr}}
			ctx, err := a.Authorize(t.Context(), "user-a", "workspace-a")
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v want=%v", err, test.want)
			}
			if test.want == nil {
				got, ok := iam.PrincipalFromContext(ctx)
				if !ok || got.SubjectID != "user-a" {
					t.Fatalf("principal=%#v", got)
				}
			}
		})
	}
	a := AccessAuthorizer{Principals: accessPrincipal{principal: principal}, Organizations: accessOrganization{}}
	if _, err := a.Authorize(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "another-user"}), "user-a", "workspace-a"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("impersonation error=%v", err)
	}
	if _, err := (AccessAuthorizer{}).Authorize(t.Context(), "user-a", "workspace-a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing dependencies error=%v", err)
	}
}
