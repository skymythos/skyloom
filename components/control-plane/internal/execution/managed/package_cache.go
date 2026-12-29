package managed

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path"
	"strings"
	"sync"
)

const (
	defaultPackageCacheEntries   = 32
	defaultPackageCacheMaxBytes  = 64 << 20
	defaultPackageCacheMaxItemSz = 16 << 20
)

var defaultPackageArchiveCache = newPackageArchiveCache(
	defaultPackageCacheEntries,
	defaultPackageCacheMaxBytes,
	defaultPackageCacheMaxItemSz,
)

type cachedPackageEntry struct {
	key  string
	data []byte
}

// packageArchiveCache provides bounded LRU caching for digest-verified capability zip archives.
type packageArchiveCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	maxItemSz  int64
	totalBytes int64
	order      *list.List
	entries    map[string]*list.Element
}

func newPackageArchiveCache(maxEntries int, maxBytes, maxItemSz int64) *packageArchiveCache {
	return &packageArchiveCache{
		maxEntries: max(maxEntries, 1),
		maxBytes:   max(maxBytes, 1),
		maxItemSz:  maxItemSz,
		order:      list.New(),
		entries:    make(map[string]*list.Element),
	}
}

func packageCacheKey(resolvedURL, bearer, expectedDigest string) (string, bool) {
	want := strings.ToLower(strings.TrimSpace(expectedDigest))
	if want == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(resolvedURL + "\x00" + strings.TrimSpace(bearer) + "\x00" + want))
	return hex.EncodeToString(sum[:]), true
}

func (c *packageArchiveCache) get(key string) ([]byte, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(elem)
	return elem.Value.(*cachedPackageEntry).data, true
}

func (c *packageArchiveCache) put(key string, data []byte) {
	if c == nil || key == "" || len(data) == 0 {
		return
	}
	if c.maxItemSz > 0 && int64(len(data)) > c.maxItemSz {
		return
	}
	copied := append([]byte(nil), data...)
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		old := elem.Value.(*cachedPackageEntry)
		c.totalBytes -= int64(len(old.data))
		old.data = copied
		c.totalBytes += int64(len(copied))
		c.order.MoveToFront(elem)
		c.evictLocked()
		return
	}
	entry := &cachedPackageEntry{key: key, data: copied}
	elem := c.order.PushFront(entry)
	c.entries[key] = elem
	c.totalBytes += int64(len(copied))
	c.evictLocked()
}

func (c *packageArchiveCache) evictLocked() {
	for c.order.Len() > 0 && (c.order.Len() > c.maxEntries || c.totalBytes > c.maxBytes) {
		back := c.order.Back()
		if back == nil {
			return
		}
		c.order.Remove(back)
		entry := back.Value.(*cachedPackageEntry)
		delete(c.entries, entry.key)
		c.totalBytes -= int64(len(entry.data))
	}
}

type extractedPackageFile struct {
	rel  string
	mode fs.FileMode
	data []byte
}

func buildPackageTarGz(pkgName string, isCLI bool, files []extractedPackageFile) ([]byte, error) {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, f := range files {
		err := appendExtractedTarEntries(tw, pkgName, isCLI, f)
		if err == nil {
			continue
		}
		_ = tw.Close()
		_ = gzw.Close()
		return nil, err
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, err
	}
	if err := gzw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func appendExtractedTarEntries(tw *tar.Writer, pkgName string, isCLI bool, f extractedPackageFile) error {
	if isCLI {
		base := path.Base(f.rel)
		if !safeRelativeToken(base) {
			return nil
		}
		return writeTarRegularFile(tw, base, 0o755, f.data)
	}
	mode := skillTarFileMode(f)
	for _, root := range []string{".agents/skills", ".claude/skills"} {
		dest := path.Join(root, pkgName, f.rel)
		if err := writeTarRegularFile(tw, dest, mode, f.data); err != nil {
			return err
		}
	}
	return nil
}

func skillTarFileMode(f extractedPackageFile) int64 {
	if isExecutableSkillFile(f.rel, f.mode, f.data) {
		return 0o755
	}
	return 0o644
}

func isExecutableSkillFile(rel string, mode fs.FileMode, data []byte) bool {
	if mode&0o111 != 0 {
		return true
	}
	if bytes.HasPrefix(data, []byte("#!")) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(rel))
	if strings.HasPrefix(lower, "scripts/") || strings.Contains(lower, "/scripts/") ||
		strings.HasPrefix(lower, "bin/") || strings.Contains(lower, "/bin/") {
		return true
	}
	switch strings.ToLower(path.Ext(lower)) {
	case ".sh", ".bash", ".zsh":
		return true
	default:
		return false
	}
}

func writeTarRegularFile(tw *tar.Writer, name string, mode int64, data []byte) error {
	hdr := &tar.Header{
		Name: name,
		Mode: mode,
		Size: int64(len(data)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}
