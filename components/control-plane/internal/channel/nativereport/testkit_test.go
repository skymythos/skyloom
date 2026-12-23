package nativereport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type diskBodies struct{ root string }

func (b diskBodies) Put(_ context.Context, key string, body []byte, _ string) (string, error) {
	path := filepath.Join(b.root, key)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	return digest(body), os.WriteFile(path, body, 0600)
}
func (b diskBodies) Get(_ context.Context, key string, max int64) ([]byte, error) {
	body, err := os.ReadFile(filepath.Join(b.root, key))
	if int64(len(body)) > max {
		return nil, ErrInvalid
	}
	return body, err
}

type larkFixture struct {
	mu            sync.Mutex
	creates       int
	readable      bool
	unknown, deny bool
}

func (c *larkFixture) Call(_ context.Context, name string, args any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if args.(map[string]any)["useUAT"] != true {
		return nil, errors.New("user identity required")
	}
	switch name {
	case "docx_builtin_import":
		c.creates++
		if c.unknown {
			return nil, ErrUnknown
		}
		return json.RawMessage(fmt.Sprintf(`{"result":{"job_status":0,"type":"docx","token":"doc%d","url":"https://team.larksuite.com/docx/doc%d"}}`, c.creates, c.creates)), nil
	case "drive_v1_permissionMember_list":
		if c.deny {
			return nil, ErrPermission
		}
		if c.readable {
			return json.RawMessage(`{"members":[{"member_type":"openchat","member_id":"chat","perm":"view"}]}`), nil
		}
		return json.RawMessage(`{"members":[]}`), nil
	case "drive_v1_permissionMember_create":
		data := args.(map[string]any)["data"].(map[string]any)
		if data["member_id"] != "chat" || data["perm"] != "view" {
			return nil, ErrPermission
		}
		c.readable = true
		return json.RawMessage(`{"member":{"member_type":"openchat","member_id":"chat","perm":"view"}}`), nil
	default:
		return nil, ErrInvalid
	}
}

type reportFixture struct {
	store     Postgres
	scope     Scope
	input     Input
	service   *Service
	native    *larkFixture
	groups    *groupchat.Service
	principal identity.Principal
}

func newReportFixture(t *testing.T) reportFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	bodies := diskBodies{t.TempDir()}
	groups, err := groupchat.New(t.Context(), pool, bodies)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	group, err := groups.Create(t.Context(), principal, groupchat.CreateRequest{Name: "讨论群", WorkspaceID: "ws", IdempotencyKey: "group"})
	if err != nil {
		t.Fatal(err)
	}
	channel := groupchat.Channel{Provider: "lark", InstallationID: "installation", ExternalGroupID: "chat"}
	if err = groups.BindChannel(t.Context(), principal, group.ID, channel); err != nil {
		t.Fatal(err)
	}
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	proof := collaborationrun.RootProof{Source: collaborationrun.SourceWebTurn, OrganizationID: "org", OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", MessageID: "message", RootRequestKey: "root", ProofDigest: "proof", CoordinatorID: "fusion-bot", Project: collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: "conv"}, Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceGroup, ID: group.ID}}
	root, _, err := repo.OpenRoot(t.Context(), collaborationrun.OpenRootInput{BudgetMode: collaborationrun.BudgetNone, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv", Proof: proof})
	if err != nil {
		t.Fatal(err)
	}
	f := reportFixture{store: Postgres{pool}, scope: Scope{RootID: root.ID, OwnerID: "owner", WorkspaceID: "ws", GroupID: group.ID, TopicID: group.TopicID, EmployeeID: "employee", Provider: "lark", InstallationID: "installation", ExternalChatID: "chat", RequirementRevision: 1}, input: Input{CommandID: "report", Title: "方案调研", Summary: "结论", Markdown: "# 完整报告\n\nA 和 B 的对比。", Connection: Connection{AssetID: "lark-mcp", Version: "1", EnvironmentID: "default"}}, native: &larkFixture{}, groups: groups, principal: principal}
	if err = f.store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.service = &Service{Store: f.store, Bodies: bodies, Authorize: func(_ context.Context, s Scope) error {
		if s.OwnerID != "owner" {
			return ErrForbidden
		}
		return nil
	}, Connect: func(context.Context, Scope, Connection) (Native, error) { return Lark{Caller: f.native}, nil }, Queue: func(ctx context.Context, v Version) (int64, error) {
		result, err := groups.SendAgent(ctx, principal, groupchat.SendAgentRequest{EmployeeID: v.Scope.EmployeeID, SendRequest: groupchat.SendRequest{GroupChatID: v.Scope.GroupID, TopicID: v.Scope.TopicID, Text: v.URL, IdempotencyKey: v.ID, DeliveryChannel: &channel}})
		return result.Event.Seq, err
	}}
	return f
}
