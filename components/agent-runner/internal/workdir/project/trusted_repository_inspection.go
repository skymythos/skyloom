package project

import (
	"bytes"
	"context"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

// inspectionPaths 用 Git 的 ignore 规则限定安全遍历；尾斜线表示 Git 折叠的未跟踪目录。
func (r *trustedRepositoryReader) inspectionPaths(ctx context.Context) (map[string]bool, error) {
	visible := make(map[string]bool)
	for _, flags := range [][]string{{"--cached"}, {"--others", "--exclude-standard"}} {
		data, err := r.gitListedPaths(ctx, flags...)
		if err != nil {
			return nil, err
		}
		if err := collectInspectionPaths(visible, data); err != nil {
			return nil, err
		}
	}
	return visible, nil
}

func collectInspectionPaths(visible map[string]bool, data []byte) error {
	for raw := range bytes.SplitSeq(bytes.TrimSuffix(data, []byte{0}), []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		listed := string(raw)
		recursive := strings.HasSuffix(listed, "/")
		name := strings.TrimSuffix(listed, "/")
		if !trustedCopyAllowed(name, false, false) {
			continue
		}
		if !validSessionFilePath(name) {
			return errRepositoryReadRestricted
		}
		visible[name] = visible[name] || recursive
		for ancestor := path.Dir(name); ancestor != "."; ancestor = path.Dir(ancestor) {
			if _, exists := visible[ancestor]; !exists {
				visible[ancestor] = false
			}
		}
		if len(visible) > trustedRepositoryMaxEntries {
			return errRepositoryReadRestricted
		}
	}
	return nil
}

func (r *trustedRepositoryReader) copyInspectionFiles(ctx context.Context, source *safefs.Root, copier *trustedRepositoryCopy) error {
	visible, err := r.inspectionPaths(ctx)
	if err != nil {
		return err
	}
	copier.visiblePaths = visible
	return copier.tree(source, r.directory, false)
}
