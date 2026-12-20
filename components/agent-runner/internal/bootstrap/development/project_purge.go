package development

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	projectide "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/ide/project"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	"path/filepath"
	"slices"
)

func configureProjectPurger(store *agentconversation.Store, ide *projectide.Host, native *agentsession.Manager, root string, gate *projectworkdir.ProjectPurgeGate, editor *projectworkdir.WorkspaceEditor) {
	quiescer := projectPurgeQuiescer{ide: ide, native: native, root: root, wait: store.WaitProjectPurgeExecutions}
	store.SetProjectPurgeWorkspace(&projectworkdir.ProjectPurger{Root: root, Gate: gate, Editor: editor, PurgeNative: native.PurgeConversation, PurgeIDE: ide.PurgeWorkspace, Quiesce: quiescer.acquire})
}

type projectPurgeQuiescer struct {
	ide    *projectide.Host
	native *agentsession.Manager
	root   string
	wait   func(context.Context, agentconversation.ProjectPurgePlan) error
}

func (q projectPurgeQuiescer) acquire(ctx context.Context, plan agentconversation.ProjectPurgePlan) (func(), error) {
	releases := []func(){}
	release := func() {
		for _, done := range slices.Backward(releases) {
			done()
		}
	}
	roots, err := purgeIDERoots(q.root, plan)
	if err != nil {
		return nil, err
	}
	for _, path := range roots {
		done, e := q.ide.ForceQuiesceWorkspace(ctx, plan.Project.WorkspaceID, path)
		if e != nil {
			release()
			return nil, errors.Join(agentconversation.ErrConflict, e)
		}
		releases = append(releases, done)
	}
	for _, id := range plan.Conversations {
		done, e := q.native.ForceQuiesceConversation(ctx, plan.Project.WorkspaceID, id)
		if e != nil {
			release()
			return nil, errors.Join(agentconversation.ErrActive, e)
		}
		releases = append(releases, done)
	}
	if q.wait != nil {
		if err = q.wait(ctx, plan); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}
func purgeIDERoots(root string, plan agentconversation.ProjectPurgePlan) ([]string, error) {
	roots := []string{plan.Project.RootPath}
	for _, thread := range plan.Threads {
		if thread.Kind == "discussion" {
			continue
		}
		expected := filepath.Join(root, "threads", plan.Project.WorkspaceID, plan.Project.ID, thread.ID)
		archived := filepath.Join(root, ".fusion", "thread-workspaces", plan.Project.WorkspaceID, thread.ID, "archive", "files")
		if thread.RootPath != "" && thread.RootPath != expected && thread.RootPath != archived {
			return nil, agentconversation.ErrConflict
		}
		roots = append(roots, expected)
		if thread.RootPath == archived {
			roots = append(roots, thread.RootPath)
		}
	}
	return roots, nil
}
