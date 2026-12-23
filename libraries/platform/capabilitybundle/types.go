// Package skillbundle compiles every Skill source representation into the same
// immutable, safely materializable Bundle contract.
package skillbundle

import (
	"errors"
	"io/fs"
	"math"
)

const (
	DefaultMaxEntries    = 512
	DefaultMaxFileBytes  = int64(4 << 20)
	DefaultMaxTotalBytes = int64(4 << 20)
)

var DefaultLimits = Limits{
	MaxEntries:    DefaultMaxEntries,
	MaxFileBytes:  DefaultMaxFileBytes,
	MaxTotalBytes: DefaultMaxTotalBytes,
}

var (
	ErrInvalidBundle       = errors.New("invalid skill bundle")
	ErrInvalidLimits       = errors.New("invalid skill bundle limits")
	ErrDestinationNotEmpty = errors.New("skill bundle destination is not empty")
)

const (
	CodeInvalidArchive     = "invalid_archive"
	CodeUnsafePath         = "unsafe_path"
	CodeWrappedSkillRoot   = "wrapped_skill_root"
	CodeDuplicatePath      = "duplicate_path"
	CodePathConflict       = "path_conflict"
	CodeForbiddenType      = "forbidden_file_type"
	CodeTooManyEntries     = "too_many_entries"
	CodeFileTooLarge       = "file_too_large"
	CodeBundleTooLarge     = "bundle_too_large"
	CodeMissingSkill       = "missing_skill"
	CodeInvalidFrontmatter = "invalid_frontmatter"
)

// Limits bounds both source trees and ZIP expansion. MaxEntries counts files
// and explicit directories; MaxTotalBytes counts regular-file content only.
type Limits struct {
	MaxEntries    int
	MaxFileBytes  int64
	MaxTotalBytes int64
}

// File is the common source representation produced by Git, uploaded ZIP, and
// platform Draft adapters. Mode may describe only a regular file or directory;
// all other file types are rejected by the Compiler.
type File struct {
	Path    string
	Mode    fs.FileMode
	Content []byte
}

type Metadata struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version,omitempty"`
	// Platform 只用于 CLI 包：any 或 GOOS/GOARCH。
	Platform string `json:"platform,omitempty"`
}

type ValidationIssue struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

type ValidationReport struct {
	Valid      bool              `json:"valid"`
	EntryCount int               `json:"entryCount"`
	FileCount  int               `json:"fileCount"`
	TotalBytes int64             `json:"totalBytes"`
	SHA256     string            `json:"sha256,omitempty"`
	Metadata   Metadata          `json:"metadata"`
	Errors     []ValidationIssue `json:"errors"`
	Warnings   []ValidationIssue `json:"warnings"`
}

type Result struct {
	Files    []File
	Metadata Metadata
	Archive  []byte
	SHA256   string
	Report   ValidationReport
}

// Compiler is the deep module shared by Registry publication and Sandbox
// materialization. Callers provide files; path, type, metadata, permission,
// archive and extraction rules stay behind this interface.
type Compiler struct {
	limits Limits
}

func New(limits Limits) (*Compiler, error) {
	if limits.MaxEntries <= 0 || limits.MaxFileBytes <= 0 || limits.MaxTotalBytes <= 0 || limits.MaxFileBytes > limits.MaxTotalBytes || int64(limits.MaxEntries) > (math.MaxInt64-limits.MaxTotalBytes)/512 {
		return nil, ErrInvalidLimits
	}
	return &Compiler{limits: limits}, nil
}
