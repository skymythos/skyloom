package enterpriseconnector

import (
	"context"
	"strings"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

// DocumentSourceNode 是个人授权可读取的来源节点；ID可直接用于同步范围。
// Path相对本页父节点，由调用方依据ParentID组成完整展示路径。
// URL仅携带供应商返回或已验证的原始链接，不推测租户域名。
type DocumentSourceNode struct {
	ID                string `json:"id"`
	ParentID          string `json:"parentId,omitempty"`
	Name              string `json:"name"`
	Path              string `json:"path"`
	URL               string `json:"url,omitempty"`
	Kind              string `json:"kind"`
	HasChildren       bool   `json:"hasChildren"`
	Selectable        bool   `json:"selectable"`
	UnsupportedReason string `json:"unsupportedReason,omitempty"`
}

// DocumentSourcePage 保留供应商分页游标，空NextCursor表示本页结束。
type DocumentSourcePage struct {
	Nodes      []DocumentSourceNode `json:"nodes"`
	NextCursor string               `json:"nextCursor,omitempty"`
}

type larkTreeBrowser interface {
	BrowseTree(context.Context, grantedCredential, string, string) (DocumentSourcePage, error)
	ResolveTreeLink(context.Context, grantedCredential, string) (DocumentSourceNode, error)
}

type documentBrowserAccess struct {
	connection ContentConnection
	grant      grantedCredential
	runtime    providerRuntime
	browser    larkTreeBrowser
}

func (p *DocumentTreeProvider) documentBrowser(ctx context.Context, connectionID, workspaceID, userID string) (documentBrowserAccess, error) {
	connection, _, err := p.service.repository.GetConnection(ctx, strings.TrimSpace(connectionID))
	if err != nil || connection.Status != ConnectionActive || connection.OwnerUserID != strings.TrimSpace(userID) || strings.TrimSpace(userID) == "" || connection.WorkspaceID != strings.TrimSpace(workspaceID) {
		return documentBrowserAccess{}, ErrForbidden
	}
	root := documentsync.SourceRoot{ConnectionID: connection.ID, WorkspaceID: connection.WorkspaceID, Provider: connection.Provider}
	connection, grant, runtime, err := p.service.documentSyncGrant(ctx, root)
	if err != nil {
		return documentBrowserAccess{}, err
	}
	browser, ok := runtime.provider.(larkTreeBrowser)
	if !ok {
		return documentBrowserAccess{}, ErrProviderUnavailable
	}
	return documentBrowserAccess{connection: connection, grant: grant, runtime: runtime, browser: browser}, nil
}

// Browse 只枚举当前用户在指定工作区的个人授权内容，返回前复验撤权与配置代次。
func (p *DocumentTreeProvider) Browse(ctx context.Context, connectionID, workspaceID, userID, parentID, cursor string) (DocumentSourcePage, error) {
	access, err := p.documentBrowser(ctx, connectionID, workspaceID, userID)
	if err != nil {
		return DocumentSourcePage{}, mapDocumentSyncError(err)
	}
	page, err := access.browser.BrowseTree(ctx, access.grant, parentID, cursor)
	if err == nil {
		err = p.service.verifyGrantUse(ctx, access.connection, access.grant, access.runtime)
	}
	if err != nil {
		return DocumentSourcePage{}, mapDocumentSyncError(err)
	}
	return page, nil
}

// ResolveLink 将已验证的飞书/Lark链接解析为真实来源节点，不返回旧代次的解析结果。
func (p *DocumentTreeProvider) ResolveLink(ctx context.Context, connectionID, workspaceID, userID, rawURL string) (DocumentSourceNode, error) {
	access, err := p.documentBrowser(ctx, connectionID, workspaceID, userID)
	if err != nil {
		return DocumentSourceNode{}, mapDocumentSyncError(err)
	}
	node, err := access.browser.ResolveTreeLink(ctx, access.grant, rawURL)
	if err == nil {
		err = p.service.verifyGrantUse(ctx, access.connection, access.grant, access.runtime)
	}
	if err != nil {
		return DocumentSourceNode{}, mapDocumentSyncError(err)
	}
	return node, nil
}

var _ larkTreeBrowser = (*LarkAdapter)(nil)
