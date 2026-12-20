package workspaceagent

import api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

// validProjectLookupResult 拒绝空响应和不一致的分页事实；依赖故障不能投影成未找到。
func validProjectLookupResult(result api.ProjectLookupResult) bool {
	if !validProjectLookupPage(result) {
		return false
	}
	switch result.Status {
	case api.ProjectLookupList:
		return true
	case api.ProjectLookupMatched:
		return result.Total == 1
	case api.ProjectLookupAmbiguous:
		return result.Total > 1
	case api.ProjectLookupCandidates:
		return result.Total > 0
	case api.ProjectLookupNotFound:
		return result.Total == 0
	default:
		return false
	}
}

func validProjectLookupPage(result api.ProjectLookupResult) bool {
	if result.Items == nil || result.Total < len(result.Items) {
		return false
	}
	return result.NextOffset == nil || *result.NextOffset >= len(result.Items) && *result.NextOffset < result.Total
}
