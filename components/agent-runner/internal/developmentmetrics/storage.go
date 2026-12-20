package developmentmetrics

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type inodeKey struct {
	dev uint64
	ino uint64
}

func (source *sampler) readStorageBytes(now time.Time) (int64, error) {
	if mountRequiresDirectoryWalk(readMountInfo(), source.workspacePath) {
		return source.cachedDirectoryBytes(now), nil
	}
	usedBytes, totalBytes, err := filesystemStats(source.workspacePath)
	if err != nil {
		return 0, err
	}
	// 当底层挂载盘总量远大于实例配额（如未设目录配额的共享 NFS/宿主机盘）时，改用带缓存的目录体积统计。
	if source.storageQuotaBytes > 0 && totalBytes > source.storageQuotaBytes*2 {
		return source.cachedDirectoryBytes(now), nil
	}
	return usedBytes, nil
}

func (source *sampler) cachedDirectoryBytes(now time.Time) int64 {
	if !source.lastWalkAt.IsZero() && now.Sub(source.lastWalkAt) < storageCacheTTL {
		return source.lastWalkBytes
	}
	paths := append([]string{source.workspacePath}, source.extraPaths...)
	walked := sumDirectoryBytes(paths, maxWalkEntries)
	source.lastWalkAt = now
	source.lastWalkBytes = walked
	return walked
}

func readMountInfo() string {
	payload, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	return string(payload)
}

func mountRequiresDirectoryWalk(mountInfoContent, targetPath string) bool {
	if strings.TrimSpace(mountInfoContent) == "" || strings.TrimSpace(targetPath) == "" {
		return false
	}
	cleanTarget := filepath.Clean(targetPath)
	bestLen := -1
	bestRoot := ""
	bestFS := ""
	for line := range strings.SplitSeq(mountInfoContent, "\n") {
		root, mountPoint, fsType, ok := parseMountInfoLine(line)
		if !ok || !pathWithinMount(cleanTarget, mountPoint) || len(mountPoint) < bestLen {
			continue
		}
		bestLen = len(mountPoint)
		bestRoot = root
		bestFS = fsType
	}
	if bestLen < 0 {
		return false
	}
	return bestRoot != "/" || isSharedOrOverlayFS(bestFS)
}

func parseMountInfoLine(line string) (root, mountPoint, fsType string, ok bool) {
	before, after, found := strings.Cut(strings.TrimSpace(line), " - ")
	if !found {
		return "", "", "", false
	}
	left := strings.Fields(before)
	right := strings.Fields(after)
	if len(left) < 5 || len(right) < 1 {
		return "", "", "", false
	}
	return decodeMountInfoEscapes(left[3]), filepath.Clean(decodeMountInfoEscapes(left[4])), strings.ToLower(right[0]), true
}

func pathWithinMount(target, mountPoint string) bool {
	if mountPoint == "/" {
		return strings.HasPrefix(target, "/")
	}
	return target == mountPoint || strings.HasPrefix(target, mountPoint+"/")
}

func isSharedOrOverlayFS(fsType string) bool {
	switch fsType {
	case "nfs", "nfs4", "cifs", "smb3", "smbfs", "ceph", "9p", "overlay", "glusterfs", "lustre", "fuse":
		return true
	default:
		return strings.HasPrefix(fsType, "fuse.")
	}
}

func decodeMountInfoEscapes(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	replacer := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return replacer.Replace(value)
}

func filesystemStats(path string) (usedBytes, totalBytes int64, err error) {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil {
		return 0, 0, fmtError("read workspace filesystem", err)
	}
	bsize := int64(stats.Bsize)
	if bsize <= 0 {
		return 0, 0, errors.New("invalid filesystem block size")
	}
	var usedBlocks uint64
	if stats.Blocks > stats.Bavail {
		usedBlocks = stats.Blocks - stats.Bavail
	}
	usedBytes = multiplyClamped(usedBlocks, bsize)
	totalBytes = multiplyClamped(stats.Blocks, bsize)
	return usedBytes, totalBytes, nil
}

func fmtError(prefix string, err error) error {
	return errors.New(prefix + ": " + err.Error())
}

func multiplyClamped(blocks uint64, blockSize int64) int64 {
	if blockSize <= 0 || blocks == 0 {
		return 0
	}
	if blocks > math.MaxInt64 {
		return math.MaxInt64
	}
	signedBlocks := int64(blocks)
	if signedBlocks > math.MaxInt64/blockSize {
		return math.MaxInt64
	}
	return signedBlocks * blockSize
}

func sumDirectoryBytes(roots []string, limit int) int64 {
	seen := make(map[inodeKey]struct{})
	var total int64
	visited := 0
	for _, root := range roots {
		clean := strings.TrimSpace(root)
		if clean == "" {
			continue
		}
		total += walkRootBytes(clean, seen, &visited, limit)
	}
	return total
}

func walkRootBytes(root string, seen map[inodeKey]struct{}, visited *int, limit int) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, walkErr error) error {
		if *visited >= limit {
			return fs.SkipAll
		}
		if walkErr == nil && entry.Type().IsRegular() {
			*visited++
			total += entryUniqueSize(entry, seen)
		}
		return nil
	})
	return total
}

func entryUniqueSize(entry fs.DirEntry, seen map[inodeKey]struct{}) int64 {
	info, err := entry.Info()
	if err != nil {
		return 0
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		id := inodeKey{dev: uint64(stat.Dev), ino: stat.Ino} // #nosec G115 -- 仅用于硬链接去重键
		if _, dup := seen[id]; dup {
			return 0
		}
		seen[id] = struct{}{}
	}
	return info.Size()
}
