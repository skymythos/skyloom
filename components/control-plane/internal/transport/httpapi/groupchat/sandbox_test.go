package groupchathttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSandboxReadRequiresMembershipAndReturnsPersistentMemory(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s, err := domain.New(t.Context(), pool, diskBodies(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemoryStore(memstore.New()); err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	group, err := s.Create(t.Context(), p, domain.CreateRequest{Name: "协作群", WorkspaceID: "ws", IdempotencyKey: "create"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := s.Send(t.Context(), p, domain.SendRequest{GroupChatID: group.ID, TopicID: group.TopicID, Text: "批准发布", IdempotencyKey: "send"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Remember(t.Context(), p, domain.RememberRequest{GroupChatID: group.ID, Title: "发布决定", Body: "仅发布已核对版本", IdempotencyKey: "remember", Source: domain.MemorySource{MessageID: sent.Event.MessageID, Revision: sent.Event.Revision, Seq: sent.Event.Seq, Digest: sent.Event.Digest, TopicID: group.TopicID}})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := New(s)
	read := func(actor iam.Principal) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/group-chats/sandbox?groupChatId="+group.ID, nil)
		if actor.SubjectID != "" {
			r = r.WithContext(iam.WithPrincipal(r.Context(), actor))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := read(iam.Principal{}); w.Code != 401 {
		t.Fatalf("anonymous=%d", w.Code)
	}
	if w := read(iam.Principal{SubjectID: "bob", WorkspaceIDs: []string{"ws"}}); w.Code != 403 || strings.Contains(w.Body.String(), "发布决定") {
		t.Fatalf("nonmember=%d %s", w.Code, w.Body.String())
	}
	w := read(p)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("read=%d %s", w.Code, w.Body.String())
	}
	var body struct{ Data sandboxView }
	if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Memories) != 1 || body.Data.Memories[0].Body != "仅发布已核对版本" || len(body.Data.Members) != 1 || !body.Data.WorksUnavailable {
		t.Fatalf("response=%+v", body.Data)
	}

	if err = h.SetSandboxWorks(sandboxWorkFixture{}); err != nil {
		t.Fatal(err)
	}
	if err = h.SetSandboxWorks(sandboxWorkFixture{}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
	h.humans = &testHumanNames{names: map[string]string{"alice": "Alice"}}
	w = read(p)
	if w.Code != 200 {
		t.Fatalf("works response %d %s", w.Code, w.Body.String())
	}
	if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.WorksUnavailable || len(body.Data.Works) != 1 || body.Data.Names["alice"] != "Alice" {
		t.Fatalf("works=%+v", body.Data)
	}
	group, err = s.SetMember(t.Context(), p, domain.MemberRequest{GroupChatID: group.ID, ExpectedRevision: group.AudienceRevision, Member: domain.Member{UserID: p.SubjectID, WorkspaceID: "ws", Read: false, HistoryFrom: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if w = read(p); w.Code != 403 || strings.Contains(w.Body.String(), "发布决定") {
		t.Fatalf("revoked=%d %s", w.Code, w.Body.String())
	}
}

type sandboxWorkFixture struct{}

func (sandboxWorkFixture) SandboxWorks(context.Context, iam.Principal, domain.Group) ([]SandboxWork, error) {
	return []SandboxWork{{ID: "work-1", OwnerID: "alice", State: "accepted"}}, nil
}

func TestSandboxAllowsBoundWorkspaceAdminOnIMChannelGroupAndBlocksMember(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s, err := domain.New(t.Context(), pool, diskBodies(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemoryStore(memstore.New()); err != nil {
		t.Fatal(err)
	}
	groupID, _, err := s.EnsureAgentChannel(t.Context(), domain.Channel{
		NamespaceID:     "org-1",
		Provider:        "feishu",
		InstallationID:  "autopilot-conn:aim-1",
		ExternalGroupID: "oc_sandbox_admin_1",
		ChatName:        "SkyBot Test",
		ChannelKind:     "managed_agent",
		ConnectionID:    "aim-1",
		AgentID:         "ma-1",
	}, "ws-1")
	if err != nil {
		t.Fatal(err)
	}
	h, _ := New(s)
	_ = h.SetSandboxWorks(sandboxWorkFixture{})
	read := func(actor iam.Principal) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/group-chats/sandbox?groupChatId="+groupID, nil)
		r = r.WithContext(iam.WithPrincipal(r.Context(), actor))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	admin := iam.Principal{
		SubjectID:    "admin-1",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"ws-1"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	member := iam.Principal{
		SubjectID:    "member-1",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"ws-1"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
	}
	if w := read(member); w.Code != 403 {
		t.Fatalf("ordinary member got %d %s", w.Code, w.Body.String())
	}
	w := read(admin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "SkyBot Test") {
		t.Fatalf("workspace admin got %d %s", w.Code, w.Body.String())
	}
}
