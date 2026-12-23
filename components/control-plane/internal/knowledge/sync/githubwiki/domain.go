// Package githubwiki 使用个人 Git Connector 凭据读取 GitHub Wiki 的不可变快照。
// Wiki 是独立的 .wiki.git 仓库；本包不读取主仓库 Contents API，也不发布知识。
package githubwiki

import (
	"context"
	"errors"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

var (
	ErrInvalid     = errors.New("invalid GitHub Wiki request")
	ErrUnavailable = errors.New("GitHub Wiki is unavailable, uninitialized, or inaccessible")
	ErrLimit       = errors.New("GitHub Wiki resource limit exceeded")
	ErrContent     = errors.New("GitHub Wiki contains unsupported or unsafe document content")
	ErrNoDocuments = errors.New("GitHub Wiki contains no supported document pages")
)

// CredentialResolver 只解析当前个人凭据；Secret 只在本次读取的进程内使用。
type CredentialResolver interface {
	ResolveReadOnlySync(context.Context, gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error)
}

// Request 标识个人凭据和主仓库的 owner/repo，不接受任意远端 URL 或分支。
// Prepare 填充版本后，Read/Authorize 才接受此请求，防止运行中换凭据悄然扩权。
type Request struct {
	Credential gitconnector.ReadOnlySyncRequest
	Repository string
}

// Document 保留 Wiki 正文原文；非 Markdown 标记语言显式作为纯文本导入。
// Revision 是文件 blob OID，其他页面变化不会改变该正文的版本。
type Document struct {
	Path         string
	Title        string
	CanonicalURL string
	Revision     string
	MediaType    string
	Content      []byte
}

// Snapshot 来自同一 Wiki 默认 HEAD 提交；Documents 不含图片、布局文件和子模块。
type Snapshot struct {
	Commit      string
	CommittedAt time.Time
	Documents   []Document
}

// Options 约束单次读取的正文数量、字节与总时限；零值采用默认值。
// 默认最多 5000 篇、每篇 4 MiB、正文合计 32 MiB、临时仓库 128 MiB、90 秒。
// 仓库预算在 clone 和每次 blob 读取后核验；Git 传输本身由超时及 blob 过滤约束。
type Options struct {
	MaxDocuments       int
	MaxFileBytes       int64
	MaxTotalBytes      int64
	MaxRepositoryBytes int64
	Timeout            time.Duration
}

// Reader 不保留凭据、临时仓库或正文缓存，可供多个有独立 context 的调用共享。
type Reader struct {
	credentials CredentialResolver
	options     Options
}

// NewReader 创建只读 Wiki 读取器；Options{} 使用默认资源边界。
// 例如 nil resolver 或负数预算 → ErrInvalid；不访问远端、不创建临时目录。
func NewReader(credentials CredentialResolver, options Options) (*Reader, error) {
	if credentials == nil {
		return nil, ErrInvalid
	}
	options = defaultOptions(options)
	if !validDocumentOptions(options) || !validExecutionOptions(options) {
		return nil, ErrInvalid
	}
	return &Reader{credentials: credentials, options: options}, nil
}

func validDocumentOptions(options Options) bool {
	return options.MaxDocuments > 0 && options.MaxDocuments <= 10000 && options.MaxFileBytes > 0 && options.MaxFileBytes <= 64<<20 && options.MaxTotalBytes > 0 && options.MaxTotalBytes <= 256<<20
}

func validExecutionOptions(options Options) bool {
	return options.MaxRepositoryBytes > 0 && options.MaxRepositoryBytes <= 1<<30 && options.Timeout > 0 && options.Timeout <= 10*time.Minute
}

func defaultOptions(options Options) Options {
	if options.MaxDocuments == 0 {
		options.MaxDocuments = 5000
	}
	if options.MaxFileBytes == 0 {
		options.MaxFileBytes = 4 << 20
	}
	if options.MaxTotalBytes == 0 {
		options.MaxTotalBytes = 32 << 20
	}
	if options.MaxRepositoryBytes == 0 {
		options.MaxRepositoryBytes = 128 << 20
	}
	if options.Timeout == 0 {
		options.Timeout = 90 * time.Second
	}
	return options
}
