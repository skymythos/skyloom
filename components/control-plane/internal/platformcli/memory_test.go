package platformcli

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

func TestHandlerMemoryEndpoints(t *testing.T) {
	signer, err := NewSigner([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	ms := memstore.New()
	scope := store.Scope{Owner: "u1", Agent: "root", Workspace: "ws-1", Project: "proj-1", Kind: "project"}.Normalize()
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			ID:           "mem-core",
			Level:        store.LevelCore,
			VirtualPath:  "MEMORY.md",
			Title:        "Core Memory",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "# Core",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			ID:           "mem-topic",
			Level:        store.LevelTopic,
			VirtualPath:  "topics/deploy.md",
			Title:        "Deploy Checklist",
			Summary:      "Always run smoke verification.",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "Always run smoke verification before rollout.",
		},
	}); err != nil {
		t.Fatal(err)
	}

	h, err := New(Config{
		Signer:     signer,
		Principals: fakePrincipalResolver{byID: map[string]iam.Principal{"u1": {SubjectID: "u1", Status: iam.UserActive, WorkspaceIDs: []string{"ws-1"}}}},
		Memory:     ms,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := signer.Sign(Claims{SubjectID: "u1", WorkspaceID: "ws-1", ProjectID: "proj-1", ScopeKind: ScopeTask, ExecutionID: "task-1"}, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	lsRec := doPOST(t, h, "/memory/ls", tok, `{"prefix":"topics/"}`)
	if lsRec.Code != http.StatusOK || !strings.Contains(lsRec.Body.String(), "topics/deploy.md") {
		t.Fatalf("/memory/ls = %d %s", lsRec.Code, lsRec.Body.String())
	}

	readRec := doPOST(t, h, "/memory/read", tok, `{"path":"topics/deploy.md"}`)
	if readRec.Code != http.StatusOK || !strings.Contains(readRec.Body.String(), "smoke verification") {
		t.Fatalf("/memory/read = %d %s", readRec.Code, readRec.Body.String())
	}

	missRec := doPOST(t, h, "/memory/read", tok, `{"path":"topics/missing.md"}`)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("/memory/read missing = %d, want 404", missRec.Code)
	}

	searchRec := doPOST(t, h, "/memory/search", tok, `{"query":"smoke rollout","limit":5}`)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("/memory/search = %d %s", searchRec.Code, searchRec.Body.String())
	}
	var searchBody struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(searchRec.Body.Bytes(), &searchBody); err != nil || searchBody.Count == 0 {
		t.Fatalf("expected >=1 search hit, body=%s err=%v", searchRec.Body.String(), err)
	}

	emptyHandler, err := New(Config{Signer: signer, Principals: h.cfg.Principals, Logger: h.cfg.Logger})
	if err != nil {
		t.Fatal(err)
	}
	for _, ep := range []string{"/memory/ls", "/memory/read", "/memory/search"} {
		if rec := doPOST(t, emptyHandler, ep, tok, `{"query":"x","path":"MEMORY.md"}`); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without Memory returned %d, want 503", ep, rec.Code)
		}
	}

	personalScope := store.Scope{Owner: "u1", Agent: "root", Kind: "personal"}.Normalize()
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: personalScope,
		Document: store.Document{
			ID:           "mem-secret",
			Level:        store.LevelTopic,
			VirtualPath:  "topics/private-salary.md",
			Title:        "Private Salary",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "top-secret-personal-note",
		},
	}); err != nil {
		t.Fatal(err)
	}
	sharedAgentScope := store.Scope{Owner: "workspace:ws-1", Agent: "ap-1", Workspace: "ws-1", AudienceKind: "shared", Kind: "autopilot"}.Normalize()
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: sharedAgentScope,
		Document: store.Document{
			ID:           "mem-shared-sop",
			Level:        store.LevelTopic,
			VirtualPath:  "topics/sop.md",
			Title:        "Team SOP",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "approved-workspace-sop",
		},
	}); err != nil {
		t.Fatal(err)
	}

	groupTok, err := signer.Sign(Claims{
		SubjectID:          "u1",
		WorkspaceID:        "ws-1",
		ScopeKind:          ScopeManagedRun,
		ExecutionID:        "mrun-grp-1",
		AgentID:            "ap-1",
		AudienceKind:       "im_group",
		AudienceID:         "chat-1",
		MemoryScopeKind:    "autopilot",
		MemorySharedOwner:  "workspace:ws-1",
		IsExternalIM:       true,
		IsMultiUserSession: true,
		DisablePersonalMem: true,
	}, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	blockedRead := doPOST(t, h, "/memory/read", groupTok, `{"path":"topics/private-salary.md","scopeKind":"personal"}`)
	if blockedRead.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when group run attempts personal scope read, got %d %s", blockedRead.Code, blockedRead.Body.String())
	}
	blockedSearch := doPOST(t, h, "/memory/search", groupTok, `{"query":"Private Salary","scopeKind":"personal"}`)
	if blockedSearch.Code != http.StatusOK || strings.Contains(blockedSearch.Body.String(), "top-secret-personal-note") {
		t.Fatalf("group run leaked personal memory via search: %d %s", blockedSearch.Code, blockedSearch.Body.String())
	}
	var blockedSearchBody struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(blockedSearch.Body.Bytes(), &blockedSearchBody); err != nil || blockedSearchBody.Count != 0 {
		t.Fatalf("expected 0 hits for personal search in group run, got %s err=%v", blockedSearch.Body.String(), err)
	}
	allowedRead := doPOST(t, h, "/memory/read", groupTok, `{"path":"topics/sop.md"}`)
	if allowedRead.Code != http.StatusOK || !strings.Contains(allowedRead.Body.String(), "approved-workspace-sop") {
		t.Fatalf("expected shared workspace SOP readable in group run, got %d %s", allowedRead.Code, allowedRead.Body.String())
	}
}
