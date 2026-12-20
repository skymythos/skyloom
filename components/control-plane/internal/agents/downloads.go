package agentsservice

import (
	"context"
	"sort"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// CodeCapabilityDownloads 表示 Run 有包要下载，但控制面没有配置下载签名。
const CodeCapabilityDownloads = "capability_downloads_unavailable"

// DownloadSigner 为一个 Run 签发包下载凭据。凭据只覆盖 digests 中的包，不持久化；
// 派发和每次恢复都重新签发。
type DownloadSigner interface {
	SignDownloads(runID string, digests []string) (*automation.CapabilityDownloads, error)
}

// executionRequest 构造派发或恢复用的执行请求：检查产物存储，准备节点材料，为全部包签发下载凭据，
// 并按 Run 冻结的版本解析模型凭据。当前 Hub 和执行主体授权必须仍然有效。
// 请求中的凭据都是临时的，不得持久化或写入日志。
func (s *Service) executionRequest(ctx context.Context, run *automation.Run, revision automation.Revision) (automation.ExecuteRequest, error) {
	if err := s.checkFrozenPlan(ctx, run.WorkspaceID, *run, revision); err != nil {
		return automation.ExecuteRequest{}, err
	}
	if err := s.checkArtifactStore(revision.Definition); err != nil {
		return automation.ExecuteRequest{}, err
	}
	nodes, err := s.Materialize(ctx, *run, revision)
	if err != nil {
		return automation.ExecuteRequest{}, err
	}
	nodes = attachFlowMemory(nodes, run.Memory)
	models, err := s.modelCredentials(ctx, run, revision.Definition)
	if err != nil {
		return automation.ExecuteRequest{}, err
	}
	request := executeRequest(*run, revision, nodes)
	request.Models = models
	if request.Authorization, err = s.signAttempts(*run, "", runGeneration(*run)); err != nil {
		return automation.ExecuteRequest{}, err
	}
	if request.Downloads, err = s.signDownloads(run.ID, nodes); err != nil {
		return automation.ExecuteRequest{}, err
	}
	return request, nil
}

// signDownloads 为节点材料中的全部包签发一个凭据。没有包时返回 nil。
func (s *Service) signDownloads(runID string, nodes []automation.NodeMaterialization) (*automation.CapabilityDownloads, error) {
	digests := packageDigests(nodes)
	if len(digests) == 0 {
		return nil, nil
	}
	if s.Downloads == nil {
		return nil, refuse(CodeCapabilityDownloads, "", runID)
	}
	downloads, err := s.Downloads.SignDownloads(runID, digests)
	if err != nil || downloads == nil {
		return nil, ErrUnavailable
	}
	return downloads, nil
}

// packageDigests 返回节点材料中全部包的摘要，去重并排序。
func packageDigests(nodes []automation.NodeMaterialization) []string {
	seen := map[string]bool{}
	digests := []string{}
	for _, node := range nodes {
		for _, pkg := range node.Packages {
			if !seen[pkg.Digest] {
				seen[pkg.Digest] = true
				digests = append(digests, pkg.Digest)
			}
		}
	}
	sort.Strings(digests)
	return digests
}
