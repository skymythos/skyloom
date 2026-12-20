package roleimhttp

import (
	"context"
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const maxBodyBytes = 64 << 10

func ingressFail(w http.ResponseWriter, r *http.Request, status int, code string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: http.StatusText(status)})
}

// IdentityStatusReader 查询当前用户在目标组织内是否已绑定有效企业 IM 身份。
type IdentityStatusReader interface {
	IdentityBound(ctx context.Context, organizationID, userID string) (bool, error)
}

// IdentityStatusHandler 处理 GET /api/v1/role-im/identity/status，供新建会话群聊入口核验企业 IM 身份状态。
type IdentityStatusHandler struct {
	reader IdentityStatusReader
}

// NewIdentityStatus 构造企业 IM 身份绑定状态处理器。
func NewIdentityStatus(reader IdentityStatusReader) *IdentityStatusHandler {
	return &IdentityStatusHandler{reader: reader}
}

func (h *IdentityStatusHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || r.URL.Path != "/api/v1/role-im/identity/status" {
		ingressFail(w, r, http.StatusNotFound, "role_im.not_found")
		return
	}
	p, organizationID, ok := h.resolveIdentityScope(w, r)
	if !ok {
		return
	}
	bound, err := h.reader.IdentityBound(r.Context(), organizationID, p.SubjectID)
	if err != nil {
		writeIdentityStatusError(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"bound": bound})
}

func (h *IdentityStatusHandler) resolveIdentityScope(w http.ResponseWriter, r *http.Request) (identity.Principal, string, bool) {
	p, err := authz.Principal(r.Context())
	if err != nil {
		ingressFail(w, r, http.StatusUnauthorized, "auth.unauthenticated")
		return identity.Principal{}, "", false
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
	if err != nil {
		ingressFail(w, r, http.StatusBadRequest, "role_im.invalid_request")
		return identity.Principal{}, "", false
	}
	organizationID := workspaceOrganizationID(p, values.String("workspaceId"))
	if organizationID == "" {
		ingressFail(w, r, http.StatusForbidden, "role_im.forbidden")
		return identity.Principal{}, "", false
	}
	if h == nil || h.reader == nil {
		ingressFail(w, r, http.StatusServiceUnavailable, "role_im.authority_unavailable")
		return identity.Principal{}, "", false
	}
	return p, organizationID, true
}

func workspaceOrganizationID(p identity.Principal, workspaceID string) string {
	if !p.CanAccessWorkspace(workspaceID) {
		return ""
	}
	for _, membership := range p.Memberships {
		if membership.WorkspaceID == workspaceID && membership.UserID == p.SubjectID {
			return membership.OrganizationID
		}
	}
	return ""
}

func writeIdentityStatusError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, identity.ErrForbidden) || errors.Is(err, identity.ErrAuthenticationFailed) {
		ingressFail(w, r, http.StatusForbidden, "role_im.forbidden")
		return
	}
	ingressFail(w, r, http.StatusServiceUnavailable, "role_im.authority_unavailable")
}
