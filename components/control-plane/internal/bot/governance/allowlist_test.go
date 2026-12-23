package botgovernance

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeRepository struct {
	policies  map[string]WorkspacePolicy
	entries   map[string]bool
	policyErr error
}

func (f fakeRepository) AllowlistEntryExists(_ context.Context, workspaceID, provider, externalChatID string) (bool, error) {
	return f.entries[workspaceID+"/"+provider+"/"+externalChatID], nil
}

func (f fakeRepository) GetPolicy(_ context.Context, workspaceID string) (WorkspacePolicy, error) {
	if f.policyErr != nil {
		return WorkspacePolicy{}, f.policyErr
	}
	policy, ok := f.policies[workspaceID]
	if !ok {
		return WorkspacePolicy{WorkspaceID: workspaceID}, ErrNotFound
	}
	return policy, nil
}

func TestChatAllowedFollowsTheWorkspacePolicy(t *testing.T) {
	if _, err := New(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a service without a repository was built: %v", err)
	}
	service, err := New(fakeRepository{
		policies: map[string]WorkspacePolicy{"enforced": {WorkspaceID: "enforced", EnforceChatAllowlist: true}, "open": {WorkspaceID: "open"}},
		entries:  map[string]bool{"enforced/lark/allowed": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		workspace, chat string
		want            bool
	}{
		{"enforced", "allowed", true}, {"enforced", "other", false}, {"open", "other", true}, {"ungoverned", "other", true},
	} {
		if got, err := service.ChatAllowed(t.Context(), "lark", "tenant", testCase.workspace, testCase.chat); err != nil || got != testCase.want {
			t.Fatalf("%s/%s = %t, %v", testCase.workspace, testCase.chat, got, err)
		}
	}
	if _, err = service.ChatAllowed(t.Context(), "lark", "", "open", "chat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a request without a tenant was answered: %v", err)
	}
	var missing *Service
	if _, err = missing.ChatAllowed(t.Context(), "lark", "tenant", "open", "chat"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a nil service answered: %v", err)
	}
	broken, _ := New(fakeRepository{policyErr: errors.New("database down")})
	if _, err = broken.ChatAllowed(t.Context(), "lark", "tenant", "open", "chat"); err == nil {
		t.Fatal("a policy read failure was hidden")
	}
}

// 数据库不可达时，读取失败返回错误，不当作“没有策略”。
func TestPostgresRepositoryReportsAnUnreachableDatabase(t *testing.T) {
	if _, err := NewPostgresRepository(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a repository without a pool was built: %v", err)
	}
	pool, err := pgxpool.New(t.Context(), "postgres://fusion@127.0.0.1:1/fusion?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.GetPolicy(t.Context(), "w"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("policy read error = %v", err)
	}
	if _, err = repository.AllowlistEntryExists(t.Context(), "w", "lark", "chat"); err == nil {
		t.Fatal("an entry read against an unreachable database succeeded")
	}
}
