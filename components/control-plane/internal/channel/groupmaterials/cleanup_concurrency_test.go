package groupmaterials

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type blockingMaterialBodies struct {
	testBodies
	entered, release chan struct{}
	once             sync.Once
}

func (b *blockingMaterialBodies) Put(ctx context.Context, key string, raw []byte, kind string) (string, error) {
	b.once.Do(func() { close(b.entered); <-b.release })
	return b.testBodies.Put(ctx, key, raw, kind)
}

func TestDissolutionWaitsForCurrentPutAndRejectsLatePut(t *testing.T) {
	s := materialService(t)
	summary, err := s.Enqueue(t.Context(), Scope{ExecutionID: "execution-a", OwnerID: "owner", WorkspaceID: "workspace", ConversationID: "conversation"}, materialSnapshot(), "")
	if err != nil {
		t.Fatal(err)
	}
	bodies := &blockingMaterialBodies{testBodies: s.Bodies.(testBodies), entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(bodies.release) })
	defer release()
	s.Bodies = bodies
	key := "org/group-materials/" + summary.InputID + "/raw/private"
	written := make(chan error, 1)
	go func() { written <- s.put(t.Context(), key, []byte("private group body")) }()
	<-bodies.entered
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err = s.DeleteGroupData(ctx, "group-a", []string{"execution-a"}, nil)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cleanup did not wait for active Put: %v", err)
	}
	release()
	if err = <-written; err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteGroupData(t.Context(), "group-a", []string{"execution-a"}, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.put(t.Context(), key, []byte("late resurrection")); !errors.Is(err, ErrExpired) {
		t.Fatalf("late Put accepted after dissolution: %v", err)
	}
	if _, err = s.Bodies.Get(t.Context(), key, 1024); err == nil {
		t.Fatal("late body survived dissolution")
	}
	assertMaterialCount(t, s, summary.InputID, 0)
}
