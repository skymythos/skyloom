package botgovernance

import (
	"context"
	"errors"
	"testing"
)

type collectionPolicyFixture struct {
	fakeRepository
	organization, provider, chat string
	allowed                      bool
	err                          error
}

func (f *collectionPolicyFixture) CollectionAllowed(_ context.Context, organization, provider, chat string) (bool, error) {
	f.organization, f.provider, f.chat = organization, provider, chat
	return f.allowed, f.err
}

func TestCollectionProviderParityPreservesPolicyAndNamespace(t *testing.T) {
	for _, provider := range []string{"lark", "feishu", "slack", "wecom", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			repo := &collectionPolicyFixture{allowed: true}
			service, err := New(repo)
			if err != nil {
				t.Fatal(err)
			}
			allowed, err := service.CollectionAllowed(t.Context(), "org", provider, "chat")
			if err != nil || !allowed || repo.organization != "org" || repo.provider != provider || repo.chat != "chat" {
				t.Fatalf("policy namespace changed: %+v allowed=%v error=%v", repo, allowed, err)
			}
			repo.allowed = false
			if allowed, err = service.CollectionAllowed(t.Context(), "org", provider, "chat"); err != nil || allowed {
				t.Fatal("denied policy bypassed", allowed, err)
			}
			repo.err = errors.New("policy unavailable")
			if _, err = service.CollectionAllowed(t.Context(), "org", provider, "chat"); !errors.Is(err, repo.err) {
				t.Fatal("policy failure hidden", err)
			}
			if _, err = service.CollectionAllowed(t.Context(), "", provider, "chat"); !errors.Is(err, ErrInvalid) {
				t.Fatal("missing organization accepted", err)
			}
		})
	}
}
