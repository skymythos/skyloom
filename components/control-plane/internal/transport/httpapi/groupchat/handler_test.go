package groupchathttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testHumanNames struct {
	names map[string]string
	seen  []string
}

func (r *testHumanNames) ResolveDisplayNames(_ context.Context, ids []string) (map[string]string, error) {
	r.seen = append([]string(nil), ids...)
	return r.names, nil
}

type testEmployeeNames struct {
	names map[string]employee.DisplayIdentity
	seen  []string
}

func (r *testEmployeeNames) ResolveDisplayNames(_ context.Context, ids []string) (map[string]employee.DisplayIdentity, error) {
	r.seen = append([]string(nil), ids...)
	return r.names, nil
}

func TestMessagesAuthorsRespectVisibleHistoryAndRefreshOnEmptyDelta(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s, err := domain.New(t.Context(), pool, diskBodies(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	alice := iam.Principal{SubjectID: "00000000-0000-4000-8000-000000000101", WorkspaceIDs: []string{"ws"}}
	bob := iam.Principal{SubjectID: "00000000-0000-4000-8000-000000000102", WorkspaceIDs: []string{"ws"}}
	g, err := s.Create(t.Context(), alice, domain.CreateRequest{Name: "群", WorkspaceID: "ws", IdempotencyKey: "create"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Send(t.Context(), alice, domain.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "旧消息", ActorID: "secret-agent", IdempotencyKey: "first"}); err != nil {
		t.Fatal(err)
	}
	g, err = s.SetMember(t.Context(), alice, domain.MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: domain.Member{UserID: bob.SubjectID, WorkspaceID: "ws", Read: true, Write: true, HistoryFrom: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Send(t.Context(), bob, domain.SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "新消息", ActorID: "active-agent", IdempotencyKey: "second"}); err != nil {
		t.Fatal(err)
	}
	h, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	humans := &testHumanNames{names: map[string]string{bob.SubjectID: "小博"}}
	employees := &testEmployeeNames{names: map[string]employee.DisplayIdentity{"active-agent": {ID: "active-agent", Name: "专业顾问", Kind: employee.Professional}}}
	if err = h.SetDisplayNames(humans, employees); err != nil {
		t.Fatal(err)
	}
	read := func(p iam.Principal, after int) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/group-chats/messages?groupChatId="+g.ID+"&topicId="+g.TopicID+"&afterSeq="+strconv.Itoa(after), nil)
		r = r.WithContext(iam.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := read(bob, 2)
	if w.Code != 200 {
		t.Fatalf("empty delta: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			Authors map[string]Author `json:"authors"`
			Events  []gc.Event        `json:"events"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Data.Events) != 0 || len(response.Data.Authors) != 2 || response.Data.Authors[bob.SubjectID].Name != "小博" || response.Data.Authors["active-agent"].Role != "professional" || response.Data.Authors["active-agent"].Name != "专业顾问" {
		t.Fatalf("wrong author projection: %+v", response.Data)
	}
	for _, id := range employees.seen {
		if id == "secret-agent" || id == alice.SubjectID {
			t.Fatalf("hidden history identity queried: %q", id)
		}
	}
	humans.names[bob.SubjectID] = bob.SubjectID
	employees.names["active-agent"] = employee.DisplayIdentity{ID: "active-agent", Name: "active-agent", Kind: employee.Professional}
	w = read(bob, 2)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Data.Authors[bob.SubjectID].Kind != "unknown" || response.Data.Authors[bob.SubjectID].Name != "" || response.Data.Authors["active-agent"].Kind != "unknown" || response.Data.Authors["active-agent"].Name != "" {
		t.Fatalf("ID-shaped names must stay unknown: %d %s", w.Code, w.Body.String())
	}
	if w = read(iam.Principal{SubjectID: "outsider", WorkspaceIDs: []string{"ws"}}, 0); w.Code != 403 {
		t.Fatalf("unauthorized group read: %d", w.Code)
	}
}

type diskBodies string

func (s diskBodies) Put(_ context.Context, k string, b []byte, _ string) (string, error) {
	p := filepath.Join(string(s), k)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return "", e
	}
	return gc.Digest(b), os.WriteFile(p, b, 0600)
}
func (s diskBodies) Get(_ context.Context, k string, _ int64) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(s), k))
}

type recordingExecution struct {
	calls   int
	request ExecuteRequest
}

func (e *recordingExecution) Execute(_ context.Context, _ iam.Principal, _ string, r ExecuteRequest) (any, error) {
	e.calls++
	e.request = r
	return map[string]string{"status": "accepted"}, nil
}

// Web 写入口在解码或调用领域服务前拒绝；恶意或旧网页请求不能产生群消息和执行。
func TestHTTPProjectionRejectsAllWebCommands(t *testing.T) {
	port := &recordingExecution{}
	h := &Handler{execution: port, roleUse: func(context.Context, iam.Principal, string) error {
		t.Fatal("read-only command must not authorize execution")
		return nil
	}}
	principal := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	for _, action := range []string{"create", "send", "revise", "execute", "set-member"} {
		t.Run(action, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/group-chats/"+action, bytes.NewBufferString(`{"text":"不要写入"}`))
			r = r.WithContext(iam.WithPrincipal(r.Context(), principal))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var body struct {
				Code string `json:"code"`
				Info string `json:"info"`
			}
			if w.Code != http.StatusForbidden || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != "groupchat.web_read_only" || body.Info == "" {
				t.Fatalf("command not rejected as read-only: %d %s", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" || port.calls != 0 {
				t.Fatalf("read-only command caused side effect: %+v", port)
			}
			r = httptest.NewRequest(http.MethodPost, "/api/v1/group-chats/"+action, nil)
			w = httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("authentication bypass: %d", w.Code)
			}
		})
	}
}

func TestPrincipalResolverConfigurationRejectsNilAndReplacement(t *testing.T) {
	resolver := func(context.Context, string) (iam.Principal, error) { return iam.Principal{}, nil }
	var absent *Handler
	if err := absent.SetCurrentPrincipalResolver(resolver); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("nil handler: %v", err)
	}
	h := &Handler{}
	if err := h.SetCurrentPrincipalResolver(nil); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("nil resolver: %v", err)
	}
	if err := h.SetCurrentPrincipalResolver(resolver); err != nil {
		t.Fatal(err)
	}
	if err := h.SetCurrentPrincipalResolver(resolver); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("replacement resolver: %v", err)
	}
}
