package project

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ThreadStore interface {
	Thread(context.Context, string, string) (api.Thread, error)
}

type ThreadWorkspace struct {
	root         string
	archiveLimit int64
	mu           sync.RWMutex
	quiesce      func(context.Context, string, string, bool) (func(), error)
}

type threadManifest struct {
	Thread       api.Thread      `json:"thread"`
	Prepared     bool            `json:"prepared"`
	InputsFrozen bool            `json:"inputsFrozen"`
	Snapshot     bool            `json:"snapshot"`
	Removed      map[string]bool `json:"removed"`
}

func NewThreadWorkspace(root string) *ThreadWorkspace {
	return &ThreadWorkspace{root: trustedRepositorySystemPath(filepath.Clean(root)), archiveLimit: maxThreadSnapshotBytes}
}

func (w *ThreadWorkspace) Prepare(ctx context.Context, thread api.Thread) (api.Thread, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var manifest threadManifest
	err := func() error {
		var err error
		manifest, err = w.loadOrPlan(ctx, thread)
		if err != nil || manifest.Prepared {
			return err
		}
		if err = w.prepareFiles(ctx, &manifest); err != nil {
			return err
		}
		manifest.Prepared = true
		return w.saveManifest(manifest)
	}()
	if manifest.Thread.ID != "" {
		thread.RootPath, thread.Repositories = manifest.Thread.RootPath, manifest.Thread.Repositories
	}
	return thread, err
}

func (w *ThreadWorkspace) SetQuiesce(quiesce func(context.Context, string, string, bool) (func(), error)) {
	w.quiesce = quiesce
}

func (w *ThreadWorkspace) Cleanup(ctx context.Context, thread api.Thread, discard bool) (api.Thread, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	manifest, err := w.readManifest(thread)
	if err != nil {
		return thread, err
	}
	if err = w.preflightCleanup(ctx, manifest, discard); err != nil {
		return thread, errors.Join(conversations.ErrConflict, err)
	}
	if w.quiesce != nil {
		release, err := w.quiesce(ctx, thread.WorkspaceID, w.threadRoot(thread), discard)
		if err != nil {
			return thread, threadQuiesceError(err)
		}
		defer release()
	}
	err = w.cleanupFiles(ctx, &manifest, discard)
	if manifest.Snapshot {
		thread.RootPath = w.archiveRoot(thread)
	}
	return thread, err
}

func threadQuiesceError(err error) error {
	if errors.Is(err, processes.ErrBusy) || errors.Is(err, processes.ErrResumeUnsupported) {
		return errors.Join(conversations.ErrConflict, err)
	}
	return err
}

func (w *ThreadWorkspace) cleanupFiles(ctx context.Context, manifest *threadManifest, discard bool) error {
	if err := w.preflightCleanup(ctx, *manifest, discard); err != nil {
		return err
	}
	if !manifest.Snapshot {
		if err := w.archive(ctx, *manifest); err != nil {
			if errors.Is(err, errThreadArchiveBudget) {
				return errors.Join(conversations.ErrConflict, err)
			}
			return err
		}
		manifest.Snapshot = true
		if err := w.saveManifest(*manifest); err != nil {
			return err
		}
	}
	return w.removeRegistered(ctx, manifest, discard)
}

func (w *ThreadWorkspace) threadRoot(thread api.Thread) string {
	return filepath.Join(w.root, "threads", thread.WorkspaceID, thread.ProjectID, thread.ID)
}

func (w *ThreadWorkspace) stateRoot(thread api.Thread) string {
	return filepath.Join(w.root, ".fusion", "thread-workspaces", thread.WorkspaceID, thread.ID)
}

func (w *ThreadWorkspace) archiveRoot(thread api.Thread) string {
	return filepath.Join(w.stateRoot(thread), "archive", "files")
}

func (w *ThreadWorkspace) validate(thread api.Thread) error {
	for _, id := range []string{thread.ID, thread.WorkspaceID, thread.ProjectID, thread.Name} {
		if !validSessionIdentifier(id) {
			return conversations.ErrInvalid
		}
	}
	project := thread.Context.Project
	if project.ID != thread.ProjectID || project.WorkspaceID != thread.WorkspaceID {
		return conversations.ErrInvalid
	}
	_, err := prepareDevelopmentProjectDirectory(filepath.Join(w.root, "projects", thread.WorkspaceID), project.RootPath, false)
	return err
}

func (w *ThreadWorkspace) readManifest(thread api.Thread) (threadManifest, error) {
	if err := w.validate(thread); err != nil {
		return threadManifest{}, err
	}
	var manifest threadManifest
	root, err := w.openState(thread, false)
	if err != nil {
		return manifest, err
	}
	defer func() { _ = root.Close() }()
	content, err := root.ReadFile("manifest.json")
	if err != nil {
		return manifest, err
	}
	if json.Unmarshal(content, &manifest) != nil || !sameThreadBinding(thread, manifest.Thread) || manifest.Thread.RootPath != w.threadRoot(thread) || manifest.Removed == nil {
		return manifest, conversations.ErrConflict
	}
	return manifest, w.validateRepositories(manifest.Thread)
}

func sameThreadBinding(a, b api.Thread) bool {
	return a.ID == b.ID && a.WorkspaceID == b.WorkspaceID && a.ProjectID == b.ProjectID && a.ParentConversationID == b.ParentConversationID && a.Name == b.Name && reflect.DeepEqual(a.Context, b.Context)
}

func (w *ThreadWorkspace) openState(thread api.Thread, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	relative, err := filepath.Rel(w.root, w.stateRoot(thread))
	if err != nil {
		return nil, err
	}
	if !create {
		if _, err = root.Lstat(relative); err != nil {
			return nil, err
		}
	}
	if err = secureProjectPath(root, relative, create); err != nil {
		return nil, err
	}
	return root.OpenRoot(relative)
}

func (w *ThreadWorkspace) saveManifest(manifest threadManifest) error {
	root, err := w.openState(manifest.Thread, true)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	content, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	file, err := root.OpenFile("manifest.tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(content)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	if err = root.Rename("manifest.tmp", "manifest.json"); err != nil {
		return err
	}
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (w *ThreadWorkspace) loadOrPlan(ctx context.Context, thread api.Thread) (threadManifest, error) {
	manifest, err := w.readManifest(thread)
	if err == nil {
		return manifest, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return manifest, err
	}
	if err = w.validate(thread); err != nil {
		return manifest, err
	}
	thread.RootPath = w.threadRoot(thread)
	thread.Repositories, err = w.planRepositories(ctx, thread)
	if err != nil {
		return manifest, err
	}
	manifest = threadManifest{Thread: thread, Removed: map[string]bool{}}
	return manifest, w.saveManifest(manifest)
}

func (w *ThreadWorkspace) freezeInputs(ctx context.Context, manifest *threadManifest) error {
	if manifest.InputsFrozen {
		return nil
	}
	thread := manifest.Thread
	targetInputs := filepath.Join(thread.RootPath, "inputs")
	if err := copyThreadTree(ctx, filepath.Join(thread.Context.Project.RootPath, "inputs"), targetInputs, false); err != nil {
		return err
	}
	if err := w.freezeUpstreamInputs(ctx, thread, targetInputs); err != nil {
		return err
	}
	manifest.InputsFrozen = true
	return w.saveManifest(*manifest)
}

func (w *ThreadWorkspace) freezeUpstreamInputs(ctx context.Context, thread api.Thread, targetInputs string) (err error) {
	if len(thread.UpstreamDeliveries) == 0 {
		return nil
	}
	if err = writeUpstreamManifest(targetInputs, thread.UpstreamDeliveries); err != nil {
		return err
	}
	for _, upstream := range thread.UpstreamDeliveries {
		if err = w.copyUpstreamArtifacts(ctx, thread, targetInputs, upstream); err != nil {
			return err
		}
	}
	return nil
}

func writeUpstreamManifest(targetInputs string, deliveries []api.ThreadUpstreamDelivery) (err error) {
	root, err := os.OpenRoot(targetInputs)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	encoded, err := json.MarshalIndent(deliveries, "", "  ")
	if err != nil {
		return err
	}
	file, err := root.OpenFile("upstream-dependencies.json", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(encoded)
	return errors.Join(writeErr, file.Sync(), file.Close())
}

func (w *ThreadWorkspace) copyUpstreamArtifacts(ctx context.Context, thread api.Thread, targetInputs string, upstream api.ThreadUpstreamDelivery) error {
	if !validSessionIdentifier(upstream.ThreadID) || !validSessionIdentifier(upstream.WorkItemID) {
		return nil
	}
	srcArtifacts := filepath.Join(w.root, "threads", thread.WorkspaceID, thread.ProjectID, upstream.ThreadID, "artifacts")
	info, statErr := os.Stat(srcArtifacts)
	if errors.Is(statErr, os.ErrNotExist) {
		return nil
	}
	if statErr != nil {
		return statErr
	}
	if !info.IsDir() {
		return nil
	}
	dstRel := filepath.Join("upstream", strings.ReplaceAll(upstream.WorkItemID, "/", "_"))
	if err := safefsMkdirSub(targetInputs, dstRel); err != nil {
		return err
	}
	return copyThreadTree(ctx, srcArtifacts, filepath.Join(targetInputs, dstRel), false)
}

func safefsMkdirSub(base, rel string) (err error) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return conversations.ErrInvalid
		}
		cur = filepath.Join(cur, p)
		if err := root.Mkdir(cur, 0o750); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

func (w *ThreadWorkspace) prepareFiles(ctx context.Context, manifest *threadManifest) error {
	thread := manifest.Thread
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	relative, err := filepath.Rel(w.root, thread.RootPath)
	if err != nil {
		return err
	}
	if err = secureProjectPath(root, relative, true); err != nil {
		return err
	}
	for _, scope := range []string{"inputs", "repositories", "artifacts"} {
		if err = secureProjectPath(root, filepath.Join(relative, scope), true); err != nil {
			return err
		}
	}
	if err = w.freezeInputs(ctx, manifest); err != nil {
		return err
	}
	for _, repo := range thread.Repositories {
		if err = w.prepareRepository(ctx, thread, repo); err != nil {
			return err
		}
	}
	return nil
}
