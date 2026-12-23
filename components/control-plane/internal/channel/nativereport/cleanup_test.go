package nativereport

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type cleanupContentFunc func(context.Context, string) error

func (f cleanupContentFunc) DeleteGroupWorkContent(ctx context.Context, root string) error {
	return f(ctx, root)
}

func TestCleanupUnitPreservesScopeUntilEveryBodyIsDeleted(t *testing.T) {
	scope := GroupCleanupScope{GroupIDs: []string{"group", "alias"}, RootIDs: []string{"first", "second"}}
	failure := errors.New("object deletion unavailable")
	var deleted []string
	rowsDeleted := false
	bodies := cleanupContentFunc(func(_ context.Context, root string) error {
		deleted = append(deleted, root)
		if root == "second" {
			return failure
		}
		return nil
	})
	removeRows := func(_ context.Context, actual GroupCleanupScope) error {
		if !reflect.DeepEqual(actual, scope) {
			t.Fatalf("cleanup scope changed: %+v", actual)
		}
		rowsDeleted = true
		return nil
	}
	if err := purgeGroupReports(t.Context(), scope, bodies, removeRows); !errors.Is(err, failure) || rowsDeleted {
		t.Fatalf("partial deletion lost retry scope: rows=%v error=%v", rowsDeleted, err)
	}
	bodies = func(_ context.Context, root string) error { deleted = append(deleted, root); return nil }
	if err := purgeGroupReports(t.Context(), scope, bodies, removeRows); err != nil || !rowsDeleted {
		t.Fatalf("retry did not finish: rows=%v error=%v", rowsDeleted, err)
	}
	if !reflect.DeepEqual(deleted, []string{"first", "second", "first", "second"}) {
		t.Fatalf("retry missed a body: %v", deleted)
	}
}

func TestCleanupUnitPropagatesMetadataFailure(t *testing.T) {
	failure := errors.New("SQL commit failed")
	deleted := false
	err := purgeGroupReports(t.Context(), GroupCleanupScope{RootIDs: []string{"root"}}, cleanupContentFunc(func(context.Context, string) error {
		deleted = true
		return nil
	}), func(context.Context, GroupCleanupScope) error { return failure })
	if !deleted || !errors.Is(err, failure) {
		t.Fatalf("metadata failure hidden: deleted=%v error=%v", deleted, err)
	}
}

func TestCleanupUnitRejectsUnsafeRootBeforeObjectDeletion(t *testing.T) {
	for _, root := range []string{"", " ", ".", "..", "../private", "group/private", `group\private`} {
		t.Run(root, func(t *testing.T) {
			err := purgeGroupReports(t.Context(), GroupCleanupScope{RootIDs: []string{root}}, cleanupContentFunc(func(context.Context, string) error {
				t.Fatal("unsafe object prefix reached storage")
				return nil
			}), func(context.Context, GroupCleanupScope) error { t.Fatal("unsafe scope deleted rows"); return nil })
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("unsafe scope accepted: %v", err)
			}
		})
	}
}

type cleanupGuardStore struct {
	Store
	guard func(func() error) error
}

func (s cleanupGuardStore) WriteBody(_ context.Context, _ Scope, _ string, write func() error) error {
	return s.guard(write)
}

type cleanupBodyStore struct {
	body []byte
	put  int
	get  int
	err  error
}

func (s *cleanupBodyStore) Put(_ context.Context, _ string, body []byte, _ string) (string, error) {
	s.put++
	if s.err != nil {
		return "", s.err
	}
	s.body = append([]byte(nil), body...)
	return "", nil
}

func (s *cleanupBodyStore) Get(context.Context, string, int64) ([]byte, error) {
	s.get++
	return s.body, nil
}

func TestCleanupUnitBodyWriteRunsInsideFence(t *testing.T) {
	bodies := &cleanupBodyStore{}
	fenced := true
	inside := false
	s := Service{Bodies: bodies, Store: cleanupGuardStore{guard: func(write func() error) error {
		if fenced {
			return ErrForbidden
		}
		inside = true
		err := write()
		if bodies.put != 1 || bodies.get != 1 {
			t.Fatal("body I/O escaped fence")
		}
		inside = false
		return err
	}}}
	body := []byte("fixed report")
	if err := s.storeBody(t.Context(), Scope{}, "key", body, digest(body)); !errors.Is(err, ErrForbidden) || bodies.put != 0 {
		t.Fatalf("fenced body recreated: puts=%d error=%v", bodies.put, err)
	}
	fenced = false
	if err := s.storeBody(t.Context(), Scope{}, "key", body, digest(body)); err != nil || inside {
		t.Fatalf("live body write failed: %v", err)
	}
}
