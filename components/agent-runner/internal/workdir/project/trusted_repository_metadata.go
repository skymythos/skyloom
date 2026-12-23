package project

import (
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

var trustedOIDPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
var trustedPackPattern = regexp.MustCompile(`^pack-[0-9a-f]{40}([0-9a-f]{24})?\.(pack|idx|rev)$`)
var trustedLoosePattern = regexp.MustCompile(`^[0-9a-f]{38}([0-9a-f]{24})?$`)
var trustedHexPair = regexp.MustCompile(`^[0-9a-f]{2}$`)

type trustedGitLayout struct{ git, common string }

func trustedMetadataRelative(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".fusion" {
			return false
		}
	}
	return true
}

func trustedRepositoryLayout(root *safefs.Root, directory, allowed string) (trustedGitLayout, error) {
	info, err := root.Lstat(".git")
	if err != nil {
		return trustedGitLayout{}, err
	}
	git := filepath.Join(directory, ".git")
	if !info.IsDir() {
		content, err := trustedSmallFile(root, ".git")
		if err != nil {
			return trustedGitLayout{}, err
		}
		if !strings.HasPrefix(content, "gitdir: ") {
			return trustedGitLayout{}, errRepositoryReadRestricted
		}
		git = trustedGitPointer(directory, strings.TrimPrefix(content, "gitdir: "))
	}
	if !trustedRepositoryWithin(allowed, git) {
		return trustedGitLayout{}, errRepositoryReadRestricted
	}
	metadata, err := safefs.OpenReadOnlyMetadata(git)
	if err != nil {
		return trustedGitLayout{}, err
	}
	defer func() { _ = metadata.Close() }()
	layout, err := trustedRepositoryCommon(metadata, directory, git, allowed)
	if err == nil && !info.IsDir() && layout.git == layout.common {
		return trustedGitLayout{}, errRepositoryReadRestricted
	}
	return layout, err
}

func trustedRepositoryCommon(metadata *safefs.Root, directory, git, allowed string) (trustedGitLayout, error) {
	common := git
	value, err := trustedSmallFile(metadata, "commondir")
	if err == nil {
		common = trustedGitPointer(git, value)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return trustedGitLayout{}, err
	}
	if !trustedRepositoryWithin(allowed, common) {
		return trustedGitLayout{}, errRepositoryReadRestricted
	}
	if git != common {
		backlink, err := trustedSmallFile(metadata, "gitdir")
		if err != nil || trustedGitPointer(git, backlink) != filepath.Join(directory, ".git") {
			return trustedGitLayout{}, errRepositoryReadRestricted
		}
	}
	return trustedGitLayout{git: git, common: common}, nil
}

func trustedGitPointer(directory, value string) string {
	if !filepath.IsAbs(value) {
		value = filepath.Join(directory, value)
	}
	return trustedRepositorySystemPath(filepath.Clean(value))
}

func trustedSmallFile(root *safefs.Root, name string) (string, error) {
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	content, err := readTrustedLimited(file, 4096)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(content)), nil
}

func trustedRefName(name string) bool {
	if !strings.HasPrefix(name, "refs/") || !fs.ValidPath(name) || strings.ContainsAny(name, " ~^:?*[\\\x00\r\n\t") || strings.Contains(name, "..") || strings.Contains(name, "@{") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func validateTrustedMetadata(name string, value []byte) error {
	text := strings.TrimSpace(string(value))
	switch {
	case name == "HEAD":
		if trustedRefValue(text) {
			return nil
		}
	case strings.HasPrefix(name, "refs/"):
		if trustedRefName(name) && trustedRefValue(text) {
			return nil
		}
	case name == "packed-refs":
		return validateTrustedPackedRefs(text)
	default:
		return nil
	}
	return errRepositoryReadRestricted
}

func validateTrustedPackedRefs(text string) error {
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "^") && trustedOIDPattern.MatchString(line[1:]) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || !trustedOIDPattern.MatchString(fields[0]) || !trustedRefName(fields[1]) {
			return errRepositoryReadRestricted
		}
	}
	return nil
}

func trustedMetadataAllowed(name string, directory bool) bool {
	if name == "." {
		return true
	}
	if directory {
		return trustedMetadataDirectory(name)
	}
	if name == "HEAD" || name == "index" || name == "packed-refs" || name == "info/exclude" {
		return true
	}
	if strings.HasPrefix(name, "refs/") {
		return trustedRefName(name) && !strings.HasPrefix(name, "refs/replace/")
	}
	return trustedObjectFile(name)
}

func trustedMetadataDirectory(name string) bool {
	if name == "objects" || name == "objects/pack" || name == "refs" || name == "info" {
		return true
	}
	if suffix, ok := strings.CutPrefix(name, "objects/"); ok {
		return trustedHexPair.MatchString(suffix)
	}
	return strings.HasPrefix(name, "refs/") && trustedRefName(name)
}

func trustedObjectFile(name string) bool {
	parts := strings.Split(name, "/")
	if len(parts) != 3 || parts[0] != "objects" {
		return false
	}
	if parts[1] == "pack" {
		return trustedPackPattern.MatchString(parts[2])
	}
	return trustedHexPair.MatchString(parts[1]) && trustedLoosePattern.MatchString(parts[2])
}

func trustedRefValue(value string) bool {
	if target, ok := strings.CutPrefix(value, "ref: "); ok {
		return trustedRefName(target)
	}
	return trustedOIDPattern.MatchString(value)
}

func trustedMetadataSHA256(name string, data []byte) bool {
	value := strings.TrimSpace(string(data))
	if name != "packed-refs" {
		return len(value) == 64 && trustedOIDPattern.MatchString(value)
	}
	for line := range strings.SplitSeq(value, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && len(fields[0]) == 64 && trustedOIDPattern.MatchString(fields[0]) {
			return true
		}
	}
	return false
}
