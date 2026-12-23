package application

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type dispatchLoopPrincipal struct{}

func (dispatchLoopPrincipal) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return iam.Principal{}, workspaceagent.ErrNotFound
}

func TestProjectDispatchBackgroundStopsAndHandlesUnavailableRepository(t *testing.T) {
	t.Parallel()
	for _, configured := range []bool{false, true} {
		app := &workspaceagent.Application{}
		if configured {
			if err := app.SetProjectDispatch(chattest.NewMemoryProjectDispatchRepository(), dispatchLoopPrincipal{}); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		runProjectThreadDispatches(ctx, app)
		cancel()
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	runProjectThreadDispatches(ctx, &workspaceagent.Application{})
}
func TestProjectDispatchMachineResolverFreezesBoundTarget(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := &environment.PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	resolve := projectDispatchMachineResolver(pool)
	machine, err := resolve(environment.WithMachine(t.Context(), "explicit"), "user", "ws", "project", "parent")
	if err != nil || machine != "explicit" {
		t.Fatalf("selected=%s err=%v", machine, err)
	}
	if err = store.Bind(t.Context(), "user", "project", "project", environment.Binding{WorkspaceID: "ws", MachineID: "project-machine"}); err != nil {
		t.Fatal(err)
	}
	machine, err = resolve(t.Context(), "user", "ws", "project", "parent")
	if err != nil || machine != "project-machine" {
		t.Fatalf("project=%s err=%v", machine, err)
	}
	if err = store.Bind(t.Context(), "user", "conversation", "parent", environment.Binding{WorkspaceID: "ws", MachineID: "parent-machine"}); err != nil {
		t.Fatal(err)
	}
	machine, err = resolve(t.Context(), "user", "ws", "project", "parent")
	if err != nil || machine != "parent-machine" {
		t.Fatalf("parent=%s err=%v", machine, err)
	}
	if _, err = resolve(t.Context(), "user", "other", "project", "parent"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("cross workspace=%v", err)
	}
}
