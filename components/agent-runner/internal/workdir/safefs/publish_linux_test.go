package safefs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinkFileNoReplaceChecksSourceIdentityAndDoesNotOverwrite(t *testing.T) {
	directory, root := fixture(t)
	put(t, root, "regular", "upload")
	if err := os.Symlink("regular", filepath.Join(directory, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("directory", 0700); err != nil {
		t.Fatal(err)
	}
	original, err := root.Stat("regular")
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "replacement", "replacement")
	put(t, root, "occupied", "existing")
	fd := int(root.file.Fd())
	for _, source := range []string{"alias", "directory", "replacement"} {
		if err := linkFileNoReplace(fd, source, "published", original); !errors.Is(err, ErrPublicationSourceChanged) {
			t.Fatalf("publishing %s: %v", source, err)
		}
	}
	if _, err := root.Stat("published"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid source created a destination: %v", err)
	}
	if err := linkFileNoReplace(fd, "regular", "occupied", original); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing destination: %v", err)
	}
	if got := body(t, root, "occupied"); got != "existing" {
		t.Fatalf("existing destination changed: %q", got)
	}
	if err := linkFileNoReplace(fd, "regular", "published", original); err != nil {
		t.Fatal(err)
	}
	published, err := root.Stat("published")
	if err != nil || !os.SameFile(original, published) || body(t, root, "published") != "upload" {
		t.Fatalf("fallback did not publish the original file: %v", err)
	}
}

func TestPublishNoReplaceFallbackClassifiesErrorsAndFilesystems(t *testing.T) {
	for _, err := range []error{unix.EINVAL, unix.EOPNOTSUPP, unix.ENOSYS, fmt.Errorf("wrapped: %w", unix.EINVAL)} {
		if !renameNoReplaceUnsupported(err) {
			t.Fatalf("expected unsupported error for %v", err)
		}
	}
	for _, err := range []error{nil, unix.EEXIST, unix.EACCES} {
		if renameNoReplaceUnsupported(err) {
			t.Fatalf("unexpected unsupported error for %v", err)
		}
	}
	for _, fsType := range []int64{unix.NFS_SUPER_MAGIC, unix.V9FS_MAGIC} {
		if !isLinkNoReplaceFallbackFS(fsType) {
			t.Fatalf("expected fallback support for fsType=%#x", fsType)
		}
	}
	for _, fsType := range []int64{unix.TMPFS_MAGIC, unix.EXT4_SUPER_MAGIC} {
		if isLinkNoReplaceFallbackFS(fsType) {
			t.Fatalf("unexpected fallback support for fsType=%#x", fsType)
		}
	}
	directory, root := fixture(t)
	if HasEphemeralInodes(directory) || HasEphemeralInodes(filepath.Join(directory, "missing")) {
		t.Fatal("local filesystem unexpectedly reported ephemeral inodes")
	}
	if supportsLinkNoReplaceFallback(int(root.file.Fd())) || supportsLinkNoReplaceFallback(-1) {
		t.Fatal("local directory or invalid fd unexpectedly enabled link fallback")
	}
}
