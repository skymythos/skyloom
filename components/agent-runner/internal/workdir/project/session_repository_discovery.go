package project

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

type repositoryDiscovery struct {
	ctx               context.Context
	root              *os.Root
	activeDirectories map[string]struct{}
	values            []sessionRepository
	entries           int
	truncated         bool
}

func discoverRepositories(ctx context.Context, root *os.Root, activeDirectories map[string]struct{}) ([]sessionRepository, bool, error) {
	discovery := repositoryDiscovery{ctx: ctx, root: root, activeDirectories: activeDirectories, values: make([]sessionRepository, 0)}
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = safe.Close() }()
	if err := fs.WalkDir(safe.FS(), ".", discovery.visit); err != nil {
		return nil, false, err
	}
	sort.Slice(discovery.values, func(i, j int) bool { return discovery.values[i].Path < discovery.values[j].Path })
	return discovery.values, discovery.truncated, nil
}

func (d *repositoryDiscovery) visit(name string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	d.entries++
	if d.entries > maxRepositoryWalkEntries {
		d.truncated = true
		return fs.SkipAll
	}
	if skip, err := d.skipEntry(name, entry); skip {
		return err
	}
	if len(d.values) >= maxRepositoryCount {
		d.truncated = true
		return fs.SkipAll
	}
	return d.inspectCandidate(name)
}

func (d *repositoryDiscovery) skipEntry(name string, entry fs.DirEntry) (bool, error) {
	if entry.Type()&os.ModeSymlink != 0 {
		if entry.IsDir() {
			return true, fs.SkipDir
		}
		return true, nil
	}
	if !entry.IsDir() || name == "." {
		return true, nil
	}
	if !safefs.ValidPath(name) {
		return true, fs.SkipDir
	}
	if _, active := d.activeDirectories[name]; active {
		return true, fs.SkipDir
	}
	return false, nil
}

func (d *repositoryDiscovery) inspectCandidate(name string) error {
	metadata := path.Join(name, ".git")
	if !hasRepositoryMetadata(d.root, metadata) {
		return nil
	}
	info, err := d.root.Lstat(metadata)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("unsupported git metadata")
	}
	repoRoot, err := safefs.ScopeRoot(d.root, name)
	if err != nil {
		return fs.SkipDir
	}
	repository, valid := inspectRepository(d.ctx, d.root.Name(), name, repoRoot.Name())
	_ = repoRoot.Close()
	if !valid {
		return errors.New("unsupported repository")
	}
	d.values = append(d.values, repository)
	return fs.SkipDir
}

func hasRepositoryMetadata(root *os.Root, name string) bool {
	_, err := root.Lstat(name)
	return err == nil
}

func inspectRepository(ctx context.Context, boundary, relative, directory string) (sessionRepository, bool) {
	reader, err := newTrustedRepositoryMetadataReader(ctx, directory, boundary)
	if err != nil {
		return sessionRepository{}, false
	}
	defer func() { _ = reader.Close() }()
	return describeTrustedRepository(ctx, reader, relative), true
}

func describeTrustedRepository(ctx context.Context, reader *trustedRepositoryReader, relative string) sessionRepository {
	branchOut, err := reader.Run(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	branch := strings.TrimSpace(string(branchOut))
	if err != nil {
		branch = "detached"
	}
	headOut, err := reader.Run(ctx, "rev-parse", "--verify", "HEAD")
	head := strings.TrimSpace(string(headOut))
	if err != nil {
		head = ""
	}
	return sessionRepository{Path: filepath.ToSlash(relative), Name: path.Base(relative), Branch: branch, Head: head}
}
