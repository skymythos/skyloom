package groupchathttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type sandboxFailureNames struct{}

func (sandboxFailureNames) ResolveDisplayNames(context.Context, []string) (map[string]string, error) {
	return nil, errors.New("identity directory unavailable")
}

type sandboxReadHook func(context.Context, iam.Principal, domain.Group) ([]SandboxWork, error)

func (f sandboxReadHook) SandboxWorks(ctx context.Context, p iam.Principal, g domain.Group) ([]SandboxWork, error) {
	return f(ctx, p, g)
}
func sandboxFailureFixture(t *testing.T) (*Handler, *domain.Service, iam.Principal, domain.Group) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s, err := domain.New(t.Context(), pool, diskBodies(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	g, err := s.Create(t.Context(), p, domain.CreateRequest{Name: "不可释放的群正文", WorkspaceID: "ws", IdempotencyKey: "create"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	return h, s, p, g
}
func readSandboxFailure(h *Handler, p iam.Principal, groupID string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/group-chats/sandbox?groupChatId="+groupID, nil)
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestSandboxDependentReadsFailWithoutPartialGroupData(t *testing.T) {
	for _, fault := range []string{"names", "works", "removed-during-read", "changed-during-read"} {
		t.Run(fault, func(t *testing.T) {
			h, s, p, g := sandboxFailureFixture(t)
			if err := h.SetSandboxWorks(nil); !errors.Is(err, domain.ErrInvalid) {
				t.Fatal(err)
			}
			if fault == "names" {
				h.humans = sandboxFailureNames{}
			} else {
				reader := sandboxReadHook(func(ctx context.Context, actor iam.Principal, group domain.Group) ([]SandboxWork, error) {
					if fault == "works" {
						return nil, errors.New("execution store unavailable")
					}
					member := domain.Member{UserID: actor.SubjectID, WorkspaceID: "ws", Read: false, HistoryFrom: 1}
					if fault == "changed-during-read" {
						member = domain.Member{UserID: "new-member", WorkspaceID: "ws", Read: true, HistoryFrom: 1}
					}
					_, err := s.SetMember(ctx, actor, domain.MemberRequest{GroupChatID: group.ID, ExpectedRevision: group.AudienceRevision, Member: member})
					return []SandboxWork{{ID: "work-secret", Title: "private work summary"}}, err
				})
				if err := h.SetSandboxWorks(reader); err != nil {
					t.Fatal(err)
				}
				if err := h.SetSandboxWorks(reader); !errors.Is(err, domain.ErrInvalid) {
					t.Fatal(err)
				}
			}
			w := readSandboxFailure(h, p, g.ID)
			want := 503
			if fault == "removed-during-read" {
				want = 403
			}
			if fault == "changed-during-read" {
				want = 409
			}
			if w.Code != want || strings.Contains(w.Body.String(), g.Name) || strings.Contains(w.Body.String(), "private work summary") {
				t.Fatalf("partial response %d %s", w.Code, w.Body.String())
			}
		})
	}
}
