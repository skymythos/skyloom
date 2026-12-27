package development

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type groupActor struct {
	store    *agentconversation.Store
	sessions *agentsession.Manager
	server   *agentconversation.Server
	http     http.Handler
}

type groupHost struct {
	cfg       groupConfig
	ctx       context.Context
	cancel    context.CancelFunc
	activity  *runtimeactivity.Tracker
	lifecycle *lifecycle.PostRestoreHandler
	editor    *projectworkdir.WorkspaceEditor
	mu        sync.Mutex
	actors    map[string]*groupActor
	closed    bool
	requests  sync.WaitGroup
	closeOnce sync.Once
}

func newGroupHost(parent context.Context, cfg groupConfig) (*groupHost, error) {
	if !validGroupIdentity(cfg.id) || !validGroupIdentity(cfg.environment) || cfg.generation == 0 || !filepath.IsAbs(cfg.root) || !filepath.IsAbs(cfg.workdir) {
		return nil, errors.New("invalid group host configuration")
	}
	for _, directory := range []string{cfg.root, cfg.workdir} {
		if err := ensureGroupDirectory(directory); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(parent)
	editor, err := projectworkdir.OpenWorkspaceEditor(ctx, cfg.root, cfg.generation)
	if err != nil {
		cancel()
		return nil, err
	}
	if err = editor.Store().InvalidateWorkspaceGrants(ctx); err != nil {
		cancel()
		return nil, errors.Join(err, editor.Close())
	}
	activity := runtimeactivity.New()
	postRestore := lifecycle.NewPostRestoreHandler(lifecycle.PostRestoreConfig{
		OwnerID:       cfg.id,
		Generation:    cfg.generation,
		CredentialDir: cfg.credentialDir,
		Activity:      activity,
	})
	go safego.Run("development.watch_wall_clock_jump", func() {
		lifecycle.WatchWallClockJump(ctx, lifecycle.DefaultClockWatchInterval, lifecycle.DefaultClockJumpThreshold, lifecycle.WallClockJumpHandler(activity))
	})
	return &groupHost{cfg: cfg, ctx: ctx, cancel: cancel, activity: activity, lifecycle: postRestore, editor: editor, actors: map[string]*groupActor{}}, nil
}

// actor 将创建与请求登记放在同一临界区，关闭后不再建库或启动 Manager。
// 初始化只访问本地文件，串行化避免同一 actor 被重复恢复；请求执行在锁外进行。
func (h *groupHost) actor(ctx context.Context, user string) (*groupActor, context.Context, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.ctx.Err() != nil {
		return nil, nil, nil, errors.New("group host stopping")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	actor := h.actors[user]
	if actor == nil {
		var err error
		actor, err = h.openActor(user)
		if err != nil {
			return nil, nil, nil, err
		}
		h.actors[user] = actor
	}
	h.requests.Add(1)
	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	return actor, requestCtx, func() { stop(); cancel(); h.requests.Done() }, nil
}

func ensureGroupDirectory(directory string) error {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe group directory")
	}
	return nil
}

func (h *groupHost) actorRoot(user string) (_ string, err error) {
	root, err := os.OpenRoot(h.cfg.root)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if err = root.Mkdir(user, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	info, err := root.Lstat(user)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("unsafe group actor directory")
	}
	return filepath.Join(h.cfg.root, user), nil
}

func (h *groupHost) openActor(user string) (_ *groupActor, err error) {
	actorRoot, err := h.actorRoot(user)
	if err != nil {
		return nil, err
	}
	store, err := agentconversation.Open(filepath.Join(actorRoot, "conversations"), user)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = store.Close()
		}
	}()
	cfg := h.actorSessionConfig(user, actorRoot, store)
	sessions, err := agentsession.NewContext(h.ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = sessions.Close()
		}
	}()
	if err = store.ConfigureSidecarLifecycle(h.ctx, sessions.StopConversationSidecars); err != nil {
		return nil, err
	}
	server, err := agentconversation.NewServer(h.ctx, store, h.cfg.generation, conversationNativeExecutor{sessions: sessions, owner: user, generation: h.cfg.generation})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/internal/v1/agent-sessions/", sessions.Handler())
	mux.Handle("/internal/v1/session-workspaces/", projectworkdir.NewControlledProjectSessionWorkspaceHandler(actorRoot, user, func(context.Context, string, string, string) (string, error) { return h.cfg.workdir, nil }, h.editor, h.activity))
	return &groupActor{store: store, sessions: sessions, server: server, http: mux}, nil
}

func (h *groupHost) actorSessionConfig(user, root string, store *agentconversation.Store) agentsession.Config {
	cfg := h.cfg.sessions
	cfg.Root, cfg.OwnerID, cfg.Generation = root, user, h.cfg.generation
	cfg.Questions, cfg.Activity = store, h.activity
	cfg.PrepareThreadMemberWait = store.PrepareThreadMemberWait
	// 群环境永远不读取个人常驻 profile，也不接受 LocalCLI 身份旁路。
	cfg.LocalCLIEnvironment = nil
	cfg.AuthorizeConversation = func(ctx context.Context, workspace, conversation string) error {
		return store.AuthorizeExecution(ctx, workspace, conversation)
	}
	cfg.ResolveWorkingDirectory = func(context.Context, string, string) (string, error) { return h.cfg.workdir, nil }
	return cfg
}

func (h *groupHost) Close() {
	h.closeOnce.Do(func() {
		// 先取消初始化使用的 context，再等创建锁，避免关闭等待持锁的数据库恢复。
		h.cancel()
		h.mu.Lock()
		h.closed = true
		h.mu.Unlock()
		h.requests.Wait()
		for _, actor := range h.actors {
			actor.server.Close()
			_ = actor.sessions.Close()
			_ = actor.store.Close()
		}
		closeDevelopmentEditor(h.editor)
	})
}
