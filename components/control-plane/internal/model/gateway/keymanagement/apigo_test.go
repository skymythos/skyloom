package keymanagement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type apiGoFixture struct {
	t           *testing.T
	member      []apiGoMember
	keys        []apiGoKey
	workspace   string
	created     int
	replay      map[string]map[string]string
	status      int
	malformed   bool
	memberPages int
	keyPages    int
}

func (f *apiGoFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.t.Helper()
	if r.Header.Get("Authorization") != "Bearer management-secret" {
		f.t.Errorf("missing management authorization")
	}
	if f.status != 0 {
		http.Error(w, "failure", f.status)
		return
	}
	if f.malformed {
		if _, err := fmt.Fprint(w, `{"data":{}}`); err != nil {
			f.t.Error(err)
		}
		return
	}
	var data any
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/workspace":
		data = map[string]string{"id": f.workspace}
	case r.Method == http.MethodGet && r.URL.Path == "/v1/members":
		f.memberPages++
		data = fixturePage(r, f.member)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/api-keys":
		f.keyPages++
		data = fixturePage(r, f.keys)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/api-keys":
		var request map[string]string
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			f.t.Fatal("invalid request")
		}
		label := r.Header.Get("Idempotency-Key")
		if label != request["name"] || request["billing_type"] != "credit_balance" {
			f.t.Fatalf("unexpected creation request %v", request)
		}
		if previous, ok := f.replay[label]; ok {
			if previous["member_id"] != request["member_id"] {
				w.WriteHeader(http.StatusConflict)
				return
			}
		} else {
			f.created++
			f.replay[label] = request
			f.keys = append(f.keys, apiGoKey{ID: "key_123", Name: label, MemberID: request["member_id"], Status: "active"})
		}
		data = map[string]any{"key": f.keys[len(f.keys)-1], "full_secret": "sk-example"}
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/disable"):
		if r.Header.Get("Idempotency-Key") == "" {
			f.t.Error("disable request lacked idempotency")
		}
		for i := range f.keys {
			if "/v1/api-keys/"+f.keys[i].ID+"/disable" != r.URL.Path {
				continue
			}
			f.keys[i].Status = "disabled"
			data = f.keys[i]
			break
		}
		if data == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err := json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data}); err != nil {
		f.t.Fatal(err)
	}
}

func fixturePage[T any](r *http.Request, all []T) map[string]any {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if page < 1 || size != 100 {
		panic("invalid page request")
	}
	start := (page - 1) * size
	start = min(start, len(all))
	end := min(start+size, len(all))
	items := append([]T{}, all[start:end]...)
	return map[string]any{"items": items, "page": page, "page_size": size, "total": len(all)}
}

func newApiGoFixture(t *testing.T) (*apiGoFixture, *ApiGoClient) {
	t.Helper()
	f := &apiGoFixture{t: t, workspace: "ws_1", replay: make(map[string]map[string]string)}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	backend, err := NewApiGo(Config{Provider: "apigo", BaseURL: server.URL, Token: "management-secret", Scope: "ws_1"})
	if err != nil {
		t.Fatal(err)
	}
	return f, backend
}

func TestApiGoWorkspaceAndLifecycle(t *testing.T) {
	ctx := context.Background()
	f, backend := newApiGoFixture(t)
	f.member = []apiGoMember{{ID: "mem_1", UserID: "usr_1", Email: "Alice@example.com", Status: "active"}}
	if err := backend.Check(ctx); err != nil {
		t.Fatal(err)
	}
	id, err := backend.ResolveMember(ctx, "alice@example.com")
	if err != nil || id != "mem_1" {
		t.Fatalf("member %q %v", id, err)
	}
	member := backend.ForMember(id)
	key, err := member.Create(ctx, "fu-012345")
	if err != nil || key.ID != "key_123" || key.Secret != "sk-example" || !key.Enabled {
		t.Fatalf("create %+v %v", key, err)
	}
	replayed, err := member.Create(ctx, "fu-012345")
	if err != nil || replayed != key || f.created != 1 {
		t.Fatalf("replay %+v count %d error %v", replayed, f.created, err)
	}
	found, err := member.Find(ctx, "fu-012345")
	if err != nil || found.ID != key.ID || !found.Enabled {
		t.Fatalf("find %+v %v", found, err)
	}
	if err = member.SetEnabled(ctx, key.ID, false); err != nil {
		t.Fatal(err)
	}
	found, err = member.Find(ctx, "fu-012345")
	if err != nil || found.Enabled {
		t.Fatalf("disabled key %+v %v", found, err)
	}
	if err = member.SetEnabled(ctx, key.ID, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("restore must fail, got %v", err)
	}
	if err = member.SetEnabled(ctx, "missing", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
}

func TestApiGoPaginationAndMembership(t *testing.T) {
	ctx := context.Background()
	f, backend := newApiGoFixture(t)
	for i := range 100 {
		f.member = append(f.member, apiGoMember{ID: fmt.Sprintf("mem_%d", i), UserID: "usr_1", Email: "other@example.com", Status: "active"})
		f.keys = append(f.keys, apiGoKey{ID: fmt.Sprintf("key_%d", i), Name: fmt.Sprintf("other-%d", i), MemberID: "mem_1", Status: "active"})
	}
	f.member = append(f.member, apiGoMember{ID: "mem_target", UserID: "usr_target", Email: "person@example.com", Status: "active"})
	f.keys = append(f.keys, apiGoKey{ID: "key_target", Name: "fu-target", MemberID: "mem_target", Status: "active"})
	id, err := backend.ResolveMember(ctx, "PERSON@example.com")
	if err != nil || id != "mem_target" || f.memberPages != 2 {
		t.Fatalf("member %q pages %d error %v", id, f.memberPages, err)
	}
	_, err = backend.ForMember("mem_target").Find(ctx, "fu-target")
	if err != nil || f.keyPages != 2 {
		t.Fatalf("key pages %d error %v", f.keyPages, err)
	}
	if _, err = backend.ForMember("mem_wrong").Find(ctx, "fu-target"); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("wrong key ownership: %v", err)
	}
	f.member = append(f.member, apiGoMember{ID: "mem_second", UserID: "usr_2", Email: "person@example.com", Status: "active"})
	if _, err = backend.ResolveMember(ctx, "person@example.com"); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("duplicate membership: %v", err)
	}
	f.member[len(f.member)-1].Status = "suspended"
	f.member[len(f.member)-2].Status = "invited"
	if _, err = backend.ResolveMember(ctx, "person@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inactive membership: %v", err)
	}
}

func TestApiGoErrorsAndValidation(t *testing.T) {
	ctx := context.Background()
	f, backend := newApiGoFixture(t)
	f.workspace = "ws_other"
	if err := backend.Check(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("workspace mismatch: %v", err)
	}
	f.workspace = "ws_1"
	f.status = http.StatusForbidden
	if err := backend.Check(ctx); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("authorization: %v", err)
	}
	f.status = http.StatusConflict
	if _, err := backend.ForMember("mem_1").Create(ctx, "fu-label"); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("conflict: %v", err)
	}
	f.status = http.StatusInternalServerError
	if _, err := backend.ForMember("mem_1").Create(ctx, "fu-label"); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("indeterminate create: %v", err)
	}
	f.status = 0
	f.malformed = true
	if err := backend.Check(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing code: %v", err)
	}
	if _, err := backend.ForMember("mem_1").Create(ctx, "fu-label"); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("malformed creation: %v", err)
	}
	if _, err := backend.Create(ctx, "fu-label"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbound member: %v", err)
	}
	if _, err := NewApiGo(Config{Provider: "apigo", BaseURL: "http://remote.example", Token: "token", Scope: "ws_1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid URL: %v", err)
	}
}

func TestApiGoCheckFixedMemberAcrossPages(t *testing.T) {
	f, backend := newApiGoFixture(t)
	backend.client.config.MemberID = "mem_target"
	for i := range 100 {
		f.member = append(f.member, apiGoMember{ID: fmt.Sprintf("mem_%d", i), UserID: "user", Status: "active"})
	}
	f.member = append(f.member, apiGoMember{ID: "mem_target", UserID: "user", Status: "active"})
	if err := backend.Check(t.Context()); err != nil || f.memberPages != 2 {
		t.Fatalf("fixed member on second page: pages=%d err=%v", f.memberPages, err)
	}
	f.member = append(f.member, apiGoMember{ID: "mem_target", UserID: "user", Status: "active"})
	if err := backend.Check(t.Context()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate fixed member: %v", err)
	}
	f.member = f.member[:100]
	if err := backend.Check(t.Context()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing fixed member: %v", err)
	}
	f.member = append(f.member, apiGoMember{ID: "mem_target", UserID: "user", Status: "disabled"})
	if err := backend.Check(t.Context()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled fixed member: %v", err)
	}
}
