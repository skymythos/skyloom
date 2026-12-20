package rolememory

import (
	"errors"
	"strings"
	"testing"
)

func TestStorageKeysDistinguishEveryScopeDimension(t *testing.T) {
	scopes := map[string]Scope{
		"preference":        prefScope("u", "a"),
		"other user":        prefScope("v", "a"),
		"other agent":       prefScope("u", "b"),
		"business ws":       bizScope("u", "a", "w", ""),
		"business ws+proj":  bizScope("u", "a", "w", "p"),
		"placeholder proj":  bizScope("u", "a", "w", "-"),
		"placeholder ws":    bizScope("u", "a", "-", ""),
		"shifted boundary1": bizScope("u", "a", "wp", ""),
		"shifted boundary2": bizScope("u", "a", "w", "p2"),
		"other ws":          bizScope("u", "a", "w2", "p"),
		"group audience":    {AgentID: "a", Kind: KindBusiness, Audience: Audience{Kind: AudienceGroup, ID: "u"}, WorkspaceID: "w"},
	}
	seen := map[string]string{}
	for name, scope := range scopes {
		key := scope.storageKey()
		if len(key) != 64 {
			t.Fatalf("%s key is not a full SHA256: %q", name, key)
		}
		if other, duplicate := seen[key]; duplicate {
			t.Fatalf("%s collides with %s", name, other)
		}
		seen[key] = name
		if storage := scope.storage(); storage.Kind != "role:"+string(scope.Kind) || storage.AgentID != scope.AgentID {
			t.Fatalf("%s storage slot = %#v", name, storage)
		}
	}
}

func TestEntriesAreIsolatedByUserAgentKindWorkspaceAndProject(t *testing.T) {
	store := openStore(t, testRoot(t), nil)
	mustPut(t, store, "alice", prefScope("alice", "agent"), "same-id", "偏好", "alice 偏好")
	mustPut(t, store, "alice", bizScope("alice", "agent", "ws1", ""), "same-id", "工作区", "alice ws1 工作区")
	mustPut(t, store, "alice", bizScope("alice", "agent", "ws1", "proj1"), "same-id", "项目", "alice ws1 proj1 项目")

	cases := []struct {
		name  string
		owner string
		scope Scope
		want  int
	}{
		{"owner preference", "alice", prefScope("alice", "agent"), 1},
		{"other user preference", "bob", prefScope("bob", "agent"), 0},
		{"other agent preference", "alice", prefScope("alice", "agent-2"), 0},
		{"workspace level", "alice", bizScope("alice", "agent", "ws1", ""), 1},
		{"project level", "alice", bizScope("alice", "agent", "ws1", "proj1"), 1},
		{"other project does not cascade", "alice", bizScope("alice", "agent", "ws1", "proj2"), 0},
		{"other workspace", "alice", bizScope("alice", "agent", "ws2", ""), 0},
		{"other user business", "bob", bizScope("bob", "agent", "ws1", ""), 0},
		{"other agent business", "alice", bizScope("alice", "agent-2", "ws1", ""), 0},
	}
	for _, tc := range cases {
		if got := len(listIDs(t, store, tc.owner, tc.scope)); got != tc.want {
			t.Errorf("%s: %d entries, want %d", tc.name, got, tc.want)
		}
	}
	contents := map[string]bool{}
	for _, scope := range []Scope{prefScope("alice", "agent"), bizScope("alice", "agent", "ws1", ""), bizScope("alice", "agent", "ws1", "proj1")} {
		entries, err := store.List(t.Context(), principal("alice"), scope, false)
		if err != nil || len(entries) != 1 || entries[0].Scope != scope {
			t.Fatalf("list %#v = %#v, %v", scope, entries, err)
		}
		contents[entries[0].Content] = true
	}
	if len(contents) != 3 {
		t.Fatalf("same entry id shared a body across kinds/projects: %v", contents)
	}
}

func TestInvalidInputsAreRejectedWithoutTouchingStorage(t *testing.T) {
	root := testRoot(t)
	authorizer := &policyAuthorizer{}
	store := openStore(t, root, func(c *Config) { c.Authorizer = authorizer })
	backend := spy(store)
	alice := principal("alice")
	valid := PutRequest{Scope: bizScope("alice", "agent", "ws", "proj"), EntryID: "entry-1", Title: "标题", Content: "正文", IdempotencyKey: "key", Origin: OriginUser}
	mutations := map[string]func(*PutRequest){
		"agent traversal":       func(r *PutRequest) { r.Scope.AgentID = "../evil" },
		"agent separator":       func(r *PutRequest) { r.Scope.AgentID = "a/b" },
		"agent too long":        func(r *PutRequest) { r.Scope.AgentID = strings.Repeat("a", 129) },
		"agent empty":           func(r *PutRequest) { r.Scope.AgentID = "" },
		"workspace dot":         func(r *PutRequest) { r.Scope.WorkspaceID = ".." },
		"project separator":     func(r *PutRequest) { r.Scope.ProjectID = "p/q" },
		"workspace missing":     func(r *PutRequest) { r.Scope.WorkspaceID = "" },
		"unknown kind":          func(r *PutRequest) { r.Scope.Kind = "secret" },
		"preference with ws":    func(r *PutRequest) { r.Scope = prefScope("alice", "agent"); r.Scope.WorkspaceID = "ws" },
		"entry id traversal":    func(r *PutRequest) { r.EntryID = "../x" },
		"entry id uppercase":    func(r *PutRequest) { r.EntryID = "Entry" },
		"entry id leading dot":  func(r *PutRequest) { r.EntryID = ".hidden" },
		"entry id separator":    func(r *PutRequest) { r.EntryID = "a/b" },
		"entry id empty":        func(r *PutRequest) { r.EntryID = "" },
		"key empty":             func(r *PutRequest) { r.IdempotencyKey = "" },
		"title multiline":       func(r *PutRequest) { r.Title = "a\nb" },
		"title empty":           func(r *PutRequest) { r.Title = "  " },
		"content empty":         func(r *PutRequest) { r.Content = " \n" },
		"content nul":           func(r *PutRequest) { r.Content = "a\x00b" },
		"content over 64KiB":    func(r *PutRequest) { r.Content = strings.Repeat("x", 64<<10+1) },
		"content invalid utf-8": func(r *PutRequest) { r.Content = "\xff\xfe" },
		"origin missing":        func(r *PutRequest) { r.Origin = "" },
		"origin unknown":        func(r *PutRequest) { r.Origin = "admin" },
	}
	for name, mutate := range mutations {
		request := valid
		mutate(&request)
		if _, err := store.Put(t.Context(), alice, request); err == nil || !(errors.Is(err, ErrInvalid) || errors.Is(err, ErrForbidden)) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := store.Put(t.Context(), principal(""), valid); err == nil {
		t.Error("empty subject accepted")
	}
	if backend.calls.Load() != 0 || authorizer.calls() != 0 {
		t.Fatalf("invalid input reached backend=%d authorizer=%d", backend.calls.Load(), authorizer.calls())
	}

	// 边界值仍然可写：32KiB 正文、128 字节标识符。
	boundary := valid
	boundary.Content = strings.Repeat("x", 64<<10)
	boundary.Scope.AgentID = strings.Repeat("a", 128)
	if _, err := store.Put(t.Context(), alice, boundary); err != nil {
		t.Fatalf("boundary put: %v", err)
	}
}

func TestAudienceGateRejectsGroupUnknownAndForeignOwnerBeforeAnyAccess(t *testing.T) {
	root := testRoot(t)
	authorizer := &policyAuthorizer{}
	store := openStore(t, root, func(c *Config) { c.Authorizer = authorizer })
	backend := spy(store)
	alice := principal("alice")
	audiences := map[string]Audience{
		"group":         {Kind: AudienceGroup, ID: "alice"},
		"group foreign": {Kind: AudienceGroup, ID: "team"},
		"unknown":       {Kind: "channel", ID: "alice"},
		"empty kind":    {ID: "alice"},
		"foreign user":  {Kind: AudienceUser, ID: "bob"},
	}
	for name, audience := range audiences {
		scope := Scope{AgentID: "agent", Kind: KindBusiness, Audience: audience, WorkspaceID: "ws"}
		if _, err := store.List(t.Context(), alice, scope, false); !errors.Is(err, ErrForbidden) {
			t.Errorf("list %s: %v", name, err)
		}
		_, err := store.Put(t.Context(), alice, PutRequest{Scope: scope, EntryID: "e", Title: "t", Content: "c", IdempotencyKey: "k", Origin: OriginUser})
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("put %s: %v", name, err)
		}
		frame := frameFor("alice", "agent", "ws", "")
		frame.Audience = audience
		if _, err = store.Freeze(t.Context(), alice, "inv", frame); !errors.Is(err, ErrForbidden) {
			t.Errorf("freeze %s: %v", name, err)
		}
		if _, err = store.Replay(t.Context(), alice, "inv", frame); !errors.Is(err, ErrForbidden) {
			t.Errorf("replay %s: %v", name, err)
		}
	}
	// Frame 的 owner 必须是真实 principal，不能借别人的 Frame 授权。
	if _, err := store.Freeze(t.Context(), alice, "inv", frameFor("bob", "agent", "ws", "")); !errors.Is(err, ErrForbidden) {
		t.Errorf("foreign owner frame: %v", err)
	}
	inactive := principal("alice")
	inactive.Status = "disabled"
	if _, err := store.Freeze(t.Context(), inactive, "inv", frameFor("alice", "agent", "ws", "")); !errors.Is(err, ErrForbidden) {
		t.Errorf("inactive principal: %v", err)
	}
	if backend.calls.Load() != 0 || authorizer.calls() != 0 {
		t.Fatalf("rejected audience reached backend=%d authorizer=%d", backend.calls.Load(), authorizer.calls())
	}
}

func TestCurrentAuthorizationIsCheckedOnEveryOperationAndFailsClosed(t *testing.T) {
	root := testRoot(t)
	authorizer := &policyAuthorizer{}
	store := openStore(t, root, func(c *Config) { c.Authorizer = authorizer })
	scope := bizScope("alice", "agent", "ws", "")
	entry := mustPut(t, store, "alice", scope, "entry-1", "标题", "私有正文")
	alice := principal("alice")
	frame := frameFor("alice", "agent", "ws", "")
	mustFreeze(t, store, "alice", "inv-granted", frame)

	backend := spy(store)
	dependency := errors.New("iam down")
	for name, setup := range map[string]struct {
		deny    bool
		failure error
		want    error
	}{"revoked": {deny: true, want: ErrForbidden}, "dependency failure": {failure: dependency, want: ErrUnavailable}} {
		authorizer.set(setup.deny, setup.failure)
		before := backend.calls.Load()
		if entries, err := store.List(t.Context(), alice, scope, false); !errors.Is(err, setup.want) || entries != nil {
			t.Errorf("%s list: %v %v", name, entries, err)
		}
		if _, err := store.Put(t.Context(), alice, PutRequest{Scope: scope, EntryID: "entry-2", Title: "t", Content: "c", IdempotencyKey: "k2", Origin: OriginUser}); !errors.Is(err, setup.want) {
			t.Errorf("%s put: %v", name, err)
		}
		if _, err := store.Delete(t.Context(), alice, DeleteRequest{Scope: scope, EntryID: entry.ID, ExpectedRevision: 1, IdempotencyKey: "d", Origin: OriginUser}); !errors.Is(err, setup.want) {
			t.Errorf("%s delete: %v", name, err)
		}
		if snapshot, err := store.Freeze(t.Context(), alice, "inv-new", frame); !errors.Is(err, setup.want) || snapshot.Digest != "" || len(snapshot.Entries) != 0 || snapshot.Text != "" {
			t.Errorf("%s freeze leaked: %#v %v", name, snapshot, err)
		}
		// 已冻结 invocation 的重放同样先做当前授权，撤权后不返回原文。
		for _, replay := range []func() (Snapshot, error){
			func() (Snapshot, error) { return store.Replay(t.Context(), alice, "inv-granted", frame) },
			func() (Snapshot, error) { return store.Freeze(t.Context(), alice, "inv-granted", frame) },
		} {
			if snapshot, err := replay(); !errors.Is(err, setup.want) || snapshot.Text != "" || len(snapshot.Entries) != 0 {
				t.Errorf("%s replay leaked: %#v %v", name, snapshot, err)
			}
		}
		if backend.calls.Load() != before {
			t.Errorf("%s: backend was accessed while unauthorized", name)
		}
	}
	authorizer.set(false, nil)
	if snapshot, err := store.Replay(t.Context(), alice, "inv-granted", frame); err != nil || len(snapshot.Entries) != 1 {
		t.Fatalf("restored authorization replay = %#v, %v", snapshot, err)
	}
}

func TestOnlyExplicitUserWritesAreAccepted(t *testing.T) {
	root := testRoot(t)
	store := openStore(t, root, nil)
	backend := spy(store)
	for _, scope := range []Scope{prefScope("alice", "agent"), bizScope("alice", "agent", "ws", "")} {
		_, err := store.Put(t.Context(), principal("alice"), PutRequest{Scope: scope, EntryID: "e", Title: "t", Content: "c", IdempotencyKey: "k", Origin: OriginModel})
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("model write to %s: %v", scope.Kind, err)
		}
		_, err = store.Delete(t.Context(), principal("alice"), DeleteRequest{Scope: scope, EntryID: "e", ExpectedRevision: 1, IdempotencyKey: "k", Origin: OriginModel})
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("model delete in %s: %v", scope.Kind, err)
		}
	}
	if backend.calls.Load() != 0 {
		t.Fatal("model write reached the backend")
	}
}
