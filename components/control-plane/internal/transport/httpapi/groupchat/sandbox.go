package groupchathttp

import (
	"context"
	"net/http"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// SandboxWork 只包含获准在群内公开的工作摘要，不含个人目录、日志或凭据。
type SandboxWork struct {
	ID             string `json:"id"`
	OwnerID        string `json:"ownerId"`
	WorkspaceID    string `json:"workspaceId,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	TurnID         string `json:"turnId,omitempty"`
	State          string `json:"state"`
	Title          string `json:"title,omitempty"`
}
type SandboxWorkReader interface {
	SandboxWorks(context.Context, iam.Principal, domain.Group) ([]SandboxWork, error)
}
type sandboxView struct {
	Group            domain.Group      `json:"group"`
	Memories         []domain.Memory   `json:"memories"`
	Works            []SandboxWork     `json:"works"`
	Members          []domain.Member   `json:"members"`
	Names            map[string]string `json:"names"`
	WorksUnavailable bool              `json:"worksUnavailable"`
}

// SetSandboxWorks 由启动装配提供已有工作权威的公开投影，避免复制执行状态。
func (h *Handler) SetSandboxWorks(reader SandboxWorkReader) error {
	if reader == nil || h.sandboxWorks != nil {
		return domain.ErrInvalid
	}
	h.sandboxWorks = reader
	return nil
}
func (h *Handler) sandbox(ctx context.Context, p iam.Principal, r *http.Request) (sandboxView, error) {
	var out sandboxView
	g, err := h.s.Get(ctx, p, r.URL.Query().Get("groupChatId"))
	if err != nil {
		return out, err
	}
	out.Group = g
	out.Members = g.Members
	out.Names = map[string]string{}
	out.Works = []SandboxWork{}
	out.Memories, err = h.s.Memories(ctx, p, g.ID)
	if err != nil {
		return sandboxView{}, err
	}
	out.Names, err = h.sandboxNames(ctx, g.Members)
	if err != nil {
		return sandboxView{}, err
	}

	out.WorksUnavailable = h.sandboxWorks == nil
	if h.sandboxWorks != nil {
		out.Works, err = h.sandboxWorks.SandboxWorks(ctx, p, g)
		if err != nil {
			return sandboxView{}, err
		}
	}
	// 多端口读取期间撤权或历史范围改变时，整个响应失败，不释放旧授权内容。
	current, err := h.s.Get(ctx, p, g.ID)
	if err != nil {
		return sandboxView{}, err
	}
	if current.AudienceRevision != g.AudienceRevision || current.ProjectionScope != g.ProjectionScope {
		return sandboxView{}, domain.ErrConflict
	}
	return out, nil
}

func (h *Handler) sandboxNames(ctx context.Context, members []domain.Member) (map[string]string, error) {
	if h.humans == nil {
		return map[string]string{}, nil
	}
	ids := make([]string, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	return h.humans.ResolveDisplayNames(ctx, ids)
}
