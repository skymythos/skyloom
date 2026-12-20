package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type listStore struct {
	Store
	owner        string
	request      ListRequest
	transactions int
}

func (s *listStore) Transaction(_ context.Context, owner string, run func(Transaction) error) error {
	s.transactions++
	s.owner = owner
	return run(existingRoot{})
}
func (s *listStore) List(_ context.Context, owner string, request ListRequest) ([]Instance, int, error) {
	s.owner, s.request = owner, request
	return []Instance{}, 7, nil
}

type existingRoot struct{ Transaction }

func (existingRoot) FindRoot() (Instance, error) {
	return Instance{EmployeeID: "root-alice", OwnerUserID: "alice", Kind: Root}, nil
}

func TestListAppliesDefaultsAndDelegatesAfterEnsureRoot(t *testing.T) {
	for _, lifecycle := range []Lifecycle{"", Active, Retired} {
		t.Run(string(lifecycle), func(t *testing.T) {
			store := &listStore{}
			service := New(Config{Store: store})
			page, err := service.List(t.Context(), iam.Principal{SubjectID: "alice"}, ListRequest{Lifecycle: lifecycle})
			if err != nil || page.Total != 7 || len(page.Items) != 0 {
				t.Fatalf("list page = %#v, %v", page, err)
			}
			if store.owner != "alice" || store.request.Lifecycle != lifecycle || store.request.Page != 1 || store.request.Size != 20 {
				t.Fatalf("delegated owner/request = %s %#v", store.owner, store.request)
			}
			if store.transactions != 1 {
				t.Fatalf("EnsureRoot transactions = %d", store.transactions)
			}
		})
	}
}

func TestListRejectsInvalidLifecycleBeforeEnsuringRoot(t *testing.T) {
	for _, lifecycle := range []Lifecycle{"specialist", "ROOT", " root "} {
		t.Run(string(lifecycle), func(t *testing.T) {
			store := &listStore{}
			_, err := New(Config{Store: store}).List(t.Context(), iam.Principal{SubjectID: "alice"}, ListRequest{Lifecycle: lifecycle})
			if !errors.Is(err, ErrInvalid) || store.transactions != 0 || store.owner != "" {
				t.Fatalf("invalid lifecycle %q: err=%v, store=%#v", lifecycle, err, store)
			}
		})
	}
}

func TestListKindDelegatesBeforePaginationAndKeepsRoot(t *testing.T) {
	for _, kind := range []Kind{"", Root, Professional} {
		t.Run(string(kind), func(t *testing.T) {
			store := &listStore{}
			service := New(Config{Store: store})
			page, err := service.List(t.Context(), iam.Principal{SubjectID: "alice"}, ListRequest{Kind: kind})
			if err != nil || page.Total != 7 || len(page.Items) != 0 {
				t.Fatalf("list page = %#v, %v", page, err)
			}
			if store.owner != "alice" || store.request.Kind != kind || store.request.Page != 1 || store.request.Size != 20 {
				t.Fatalf("delegated owner/request = %s %#v", store.owner, store.request)
			}
			if store.transactions != 1 {
				t.Fatalf("EnsureRoot transactions = %d", store.transactions)
			}
		})
	}
}

func TestListRejectsUnknownKindBeforeEnsuringRoot(t *testing.T) {
	for _, kind := range []Kind{"specialist", "ROOT", " root "} {
		t.Run(string(kind), func(t *testing.T) {
			store := &listStore{}
			_, err := New(Config{Store: store}).List(t.Context(), iam.Principal{SubjectID: "alice"}, ListRequest{Kind: kind})
			if !errors.Is(err, ErrInvalid) || store.transactions != 0 || store.owner != "" {
				t.Fatalf("invalid kind %q: err=%v, store=%#v", kind, err, store)
			}
		})
	}
}
