package interaction

import (
	"context"
	"errors"
	"testing"
)

func TestIntentCanonicalization(t *testing.T) {
	i := testIntent()
	i.Inputs = nil
	a, err := intentFingerprint("task", i)
	if err != nil {
		t.Fatal(err)
	}
	i.Inputs = map[string]string{}
	b, _ := intentFingerprint("task", i)
	if a != b {
		t.Fatal("empty input differs")
	}
	i.Inputs = map[string]string{"reason": " keep spaces "}
	a, _ = intentFingerprint("task", i)
	i.Inputs["reason"] = "keep spaces"
	b, _ = intentFingerprint("task", i)
	if a == b {
		t.Fatal("input silently trimmed")
	}
	i.Inputs = map[string]string{"b": "2", "a": "1"}
	a, _ = intentFingerprint("task", i)
	i.Inputs = map[string]string{"a": "1", "b": "2"}
	b, _ = intentFingerprint("task", i)
	if a != b {
		t.Fatal("map order affects fingerprint")
	}
	i.ActorUserID = ""
	if _, err = intentFingerprint("task", i); !errors.Is(err, ErrInvalid) {
		t.Fatal("missing identity accepted")
	}
}

type forbiddenStore struct {
	Store
	accessed bool
}

func (s *forbiddenStore) Lookup(context.Context, Scope, string) (Operation, error) {
	s.accessed = true
	return Operation{}, ErrNotFound
}
func TestReceiptAuthorizationPrecedesIdempotencyRead(t *testing.T) {
	store := &forbiddenStore{}
	service, err := NewService(store, map[string]Source{"task": &sourceProbe{}}, func(context.Context, Scope) error { return ErrForbidden })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Submit(context.Background(), "task", testIntent()); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = service.Lookup(context.Background(), testIntent().Scope, "key"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if store.accessed {
		t.Fatal("revoked user read receipt")
	}
}
