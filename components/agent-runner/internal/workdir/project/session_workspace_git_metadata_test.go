package project

import (
	"io/fs"
	"testing"
	"time"
)

type vanishingEntry struct{ name string }

func (entry vanishingEntry) Name() string               { return entry.name }
func (entry vanishingEntry) IsDir() bool                { return false }
func (entry vanishingEntry) Type() fs.FileMode          { return 0 }
func (entry vanishingEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrNotExist }

type specialEntry struct{ mode fs.FileMode }

func (entry specialEntry) Name() string               { return "special" }
func (entry specialEntry) IsDir() bool                { return false }
func (entry specialEntry) Type() fs.FileMode          { return entry.mode.Type() }
func (entry specialEntry) Info() (fs.FileInfo, error) { return entry, nil }
func (entry specialEntry) Size() int64                { return 0 }
func (entry specialEntry) Mode() fs.FileMode          { return entry.mode }
func (entry specialEntry) ModTime() time.Time         { return time.Time{} }
func (entry specialEntry) Sys() any                   { return nil }

func TestGitMetadataAcceptsLockFileRemovedDuringWalk(t *testing.T) {
	t.Parallel()
	if err := checkGitMetadataEntry(vanishingEntry{name: "maintenance.lock"}); err != nil {
		t.Fatalf("removed lock file error = %v, want nil", err)
	}
	if err := vanishedGitMetadata("objects/pack", fs.ErrNotExist); err != nil {
		t.Fatalf("removed directory error = %v, want nil", err)
	}
	if err := vanishedGitMetadata(".", fs.ErrNotExist); err == nil {
		t.Fatal("missing git directory was accepted")
	}
	if err := vanishedGitMetadata("config", fs.ErrPermission); err == nil {
		t.Fatal("unreadable git metadata was accepted")
	}
}

func TestGitMetadataStillRejectsSpecialFiles(t *testing.T) {
	t.Parallel()
	for _, mode := range []fs.FileMode{fs.ModeSymlink, fs.ModeNamedPipe, fs.ModeSocket} {
		if err := checkGitMetadataEntry(specialEntry{mode: mode}); err == nil {
			t.Fatalf("git metadata with mode %v was accepted", mode)
		}
	}
}
