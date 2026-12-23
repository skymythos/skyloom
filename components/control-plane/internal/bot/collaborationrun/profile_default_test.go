package collaborationrun

import (
	"errors"
	"testing"
)

func TestPostgresEmptyRoleProfileHasFixedDigestAndCAS(t *testing.T) {
	h := newHarness(t)
	input := RoleUseProfile{OwnerUserID: h.principal.SubjectID, OrganizationID: "org-1", WorkspaceID: "ws-1", AgentID: "plain-role", ReleaseID: "plain-release", EmployeeID: "employee"}
	saved, err := h.svc.SaveRoleProfile(h.ctx, h.principal, input)
	if err != nil || saved.CapabilityDigest == "" || saved.ProfileDigest == "" || len(saved.CapabilityRefs) != 0 || saved.Revision != 1 {
		t.Fatalf("无附加能力的角色无法固定配置: %+v %v", saved, err)
	}
	if DigestCapabilityRefs(nil) != "" {
		t.Fatal("改变了旧快照的发布默认 fallback")
	}
	query := ProfileQuery{OwnerUserID: input.OwnerUserID, WorkspaceID: input.WorkspaceID, AgentID: input.AgentID, EmployeeID: input.EmployeeID, FrozenDigest: saved.ProfileDigest}
	frozen, err := h.svc.ResolveRoleProfile(h.ctx, h.principal, query)
	if err != nil || frozen.Status != "ready" || frozen.Profile.CapabilityDigest != saved.CapabilityDigest {
		t.Fatalf("无法恢复空能力的固定版本: %+v %v", frozen, err)
	}
	if _, err = h.svc.SaveRoleProfile(h.ctx, h.principal, input); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("空能力默认配置绕过版本 CAS: %v", err)
	}
	input.AgentID = "other-role"
	input.CapabilityDigest = "client-provided"
	if _, err = h.svc.SaveRoleProfile(h.ctx, h.principal, input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("保存了客户端伪造的空能力摘要: %v", err)
	}
}
