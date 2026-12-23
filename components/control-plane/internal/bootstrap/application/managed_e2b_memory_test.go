package application

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

func TestManagedSpecMemoryFirewallBlocksPersonalBaseInIM(t *testing.T) {
	t.Parallel()
	ms := memstore.New()

	personalScope := store.Scope{Owner: "u1", Agent: "root", Kind: "personal"}.Normalize()
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: personalScope,
		Document: store.Document{
			ID:           "doc-personal",
			Level:        store.LevelTopic,
			VirtualPath:  "topics/diary.md",
			Title:        "Personal Diary",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "my-private-diary-secret",
		},
	}); err != nil {
		t.Fatal(err)
	}

	directRapportScope := store.Scope{Owner: "u1", Agent: "ap-1", Workspace: "ws-1", AudienceKind: "direct_user", AudienceID: "u1", Kind: "autopilot"}.Normalize()
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: directRapportScope,
		Document: store.Document{
			ID:           "doc-direct",
			Level:        store.LevelTopic,
			VirtualPath:  "topics/direct-note.md",
			Title:        "1:1 Note",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "private-1on1-rapport-note",
		},
	}); err != nil {
		t.Fatal(err)
	}

	sharedScope := store.Scope{Owner: "workspace:ws-1", Agent: "ap-1", Workspace: "ws-1", AudienceKind: "shared", Kind: "autopilot"}.Normalize()
	if _, err := ms.Upsert(t.Context(), store.UpsertCommand{
		Scope: sharedScope,
		Document: store.Document{
			ID:           "doc-shared",
			Level:        store.LevelTopic,
			VirtualPath:  "topics/handbook.md",
			Title:        "Handbook",
			Status:       store.StatusActive,
			Enabled:      true,
			BodyMarkdown: "public-team-handbook",
		},
	}); err != nil {
		t.Fatal(err)
	}

	groupSpec := &managed.RunSpec{
		WorkspaceID:        "ws-1",
		RunID:              "mrun-group-1",
		Domain:             managed.DomainSession,
		AgentID:            "ap-1",
		ActorUserID:        "u1",
		AudienceKind:       managed.MemoryAudienceIMGroup,
		AudienceID:         "oc_group_1",
		MemoryScopeKind:    "autopilot",
		MemorySharedOwner:  "workspace:ws-1",
		IsExternalIM:       true,
		IsMultiUserSession: true,
		ClusterID:          "default",
		Nodes:              []managed.NodeSpec{{ID: "agent"}},
	}
	attachMemorySnapshotsToSpec(t.Context(), ms, groupSpec)

	var combinedGroup string
	if groupSpec.Nodes[0].Materialize != nil {
		for _, f := range groupSpec.Nodes[0].Materialize.MemorySnapshots {
			combinedGroup += f.VirtualPath + ":" + f.Content + "\n"
		}
	}
	if strings.Contains(combinedGroup, "my-private-diary-secret") || strings.Contains(combinedGroup, "private-1on1-rapport-note") {
		t.Fatalf("group sandbox snapshot leaked private memory: %s", combinedGroup)
	}
	if !strings.Contains(combinedGroup, "public-team-handbook") {
		t.Fatalf("expected shared workspace handbook in group snapshot, got: %s", combinedGroup)
	}

	signer, err := platformcli.NewSigner([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	if err := attachManagedPlatformCLIToSpec(signer, "http://cp.internal/internal/v1/platform-cli", groupSpec); err != nil {
		t.Fatal(err)
	}
	claims, err := signer.Verify(groupSpec.Nodes[0].Materialize.PlatformCLI.Token)
	if err != nil {
		t.Fatal(err)
	}
	if !claims.DisablePersonalMem || !claims.IsExternalIM || !claims.IsMultiUserSession || claims.AudienceKind != "im_group" {
		t.Fatalf("expected strict firewall claims on group CLI token, got %+v", claims)
	}

	directSpec := &managed.RunSpec{
		WorkspaceID:       "ws-1",
		RunID:             "mrun-direct-1",
		Domain:            managed.DomainSession,
		AgentID:           "ap-1",
		ActorUserID:       "u1",
		AudienceKind:      managed.MemoryAudienceIMDirect,
		AudienceID:        "u1",
		MemoryScopeKind:   "autopilot",
		MemorySharedOwner: "workspace:ws-1",
		IsExternalIM:      true,
		ClusterID:         "default",
		Nodes:             []managed.NodeSpec{{ID: "agent"}},
	}
	attachMemorySnapshotsToSpec(t.Context(), ms, directSpec)
	var combinedDirect string
	if directSpec.Nodes[0].Materialize != nil {
		for _, f := range directSpec.Nodes[0].Materialize.MemorySnapshots {
			combinedDirect += f.VirtualPath + ":" + f.Content + "\n"
		}
	}
	if strings.Contains(combinedDirect, "my-private-diary-secret") {
		t.Fatalf("1:1 IM sandbox snapshot leaked root personal base: %s", combinedDirect)
	}
	if !strings.Contains(combinedDirect, "private-1on1-rapport-note") || !strings.Contains(combinedDirect, "public-team-handbook") {
		t.Fatalf("expected 1:1 rapport note and shared handbook in 1:1 IM snapshot, got: %s", combinedDirect)
	}
}
