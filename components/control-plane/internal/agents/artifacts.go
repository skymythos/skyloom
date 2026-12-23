package agentsservice

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// CodeArtifactStoreUnavailable 表示流程有节点声明了文件，但没有配置产物存储。
// 这样的 Run 在派发时失败，不发往 Worker：没有产物存储时，文件不能暂存，也不能上传。
const CodeArtifactStoreUnavailable = "artifact_store_unavailable"

// ArtifactLinkTTL 是产物下载链接的有效期。
const ArtifactLinkTTL = 5 * time.Minute

// ArtifactSigner 为一个对象 key 生成预签名 GET 地址。requirementsnapshot.S3Store 实现它。
type ArtifactSigner interface {
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// Artifacts 是产物下载的配置。Signer 使用浏览器可以访问的地址签名。
// Bucket 与 Worker 上传产物时使用的 bucket 相同。Signer 为 nil 时下载不可用。
type Artifacts struct {
	Signer ArtifactSigner
	Bucket string
}

// configured 报告是否配置了产物存储。控制面和 Worker 读取同一份产物存储配置
// （Helm 的 automation.artifacts），所以控制面用它判断 Worker 能否处理文件。
func (a Artifacts) configured() bool { return a.Signer != nil && a.Bucket != "" }

// checkArtifactStore 在流程有节点显式声明文件（file[] 输入或输出）而没有配置产物存储时拒绝派发。
// 没有声明输出的节点有隐式的 files 输出：它是可选的，没有产物存储时 Worker 不收集文件。
func (s *Service) checkArtifactStore(def automation.Definition) error {
	if node, ok := automation.FileNode(def); ok && !s.Artifacts.configured() {
		return refuse(CodeArtifactStoreUnavailable, node, "")
	}
	return nil
}

// ArtifactLink 是一个产物的下载链接和它的过期时间。
type ArtifactLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// ArtifactURL 为 Run 的一个产物返回预签名下载链接。它依次检查以下 4 项：
//  1. 调用方可以读这个工作区。
//  2. Run 在这个工作区中。
//  3. uri 出现在 Run 某个节点的 output.files 中。
//  4. uri 的对象键在这个 Run 的前缀 automation/<工作区片段>/runs/<run>/ 下（automation.OwnsArtifactKey）。
//
// 第 3 项或第 4 项不通过时返回 ErrNotFound，所以调用方不能确认其他对象是否存在。
func (s *Service) ArtifactURL(ctx context.Context, p iam.Principal, workspace, runID, uri string) (ArtifactLink, error) {
	if !allowed(p, workspace, false) {
		return ArtifactLink{}, ErrForbidden
	}
	if !s.Artifacts.configured() {
		return ArtifactLink{}, ErrUnavailable
	}
	run, err := s.Store.GetRun(ctx, workspace, runID)
	if err != nil {
		return ArtifactLink{}, err
	}
	key, ok := strings.CutPrefix(uri, "s3://"+s.Artifacts.Bucket+"/")
	if !ok || !automation.OwnsArtifactKey(workspace, run.ID, key) || !runHasArtifact(run, uri) {
		return ArtifactLink{}, ErrNotFound
	}
	expiresAt := time.Now().Add(ArtifactLinkTTL)
	url, err := s.Artifacts.Signer.PresignGet(ctx, key, ArtifactLinkTTL)
	if err != nil {
		return ArtifactLink{}, err
	}
	return ArtifactLink{URL: url, ExpiresAt: expiresAt}, nil
}

// runHasArtifact 报告 uri 是否出现在 Run 某个节点的 output.files 中。
func runHasArtifact(run automation.Run, uri string) bool {
	for _, node := range run.Nodes {
		raw, err := json.Marshal(node.Output[automation.FilesField])
		if err != nil {
			continue
		}
		var refs []automation.ArtifactRef
		if json.Unmarshal(raw, &refs) != nil {
			continue
		}
		for _, ref := range refs {
			if ref.URI == uri {
				return true
			}
		}
	}
	return false
}
