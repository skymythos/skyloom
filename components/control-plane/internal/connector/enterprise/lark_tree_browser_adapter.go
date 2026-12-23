package enterpriseconnector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (a *LarkAdapter) BrowseTree(ctx context.Context, credential grantedCredential, parentID, cursor string) (DocumentSourcePage, error) {
	if len(cursor) > 4096 {
		return DocumentSourcePage{}, ErrInvalid
	}
	if parentID == "" {
		return a.browseWikiSpaces(ctx, credential.AccessToken, cursor)
	}
	if parentID == "drive:" {
		return a.browseDriveFolder(ctx, credential.AccessToken, "", cursor)
	}
	parent, err := larkTreeSourceID(parentID)
	if err != nil {
		return DocumentSourcePage{}, err
	}
	switch parent.kind {
	case "drive":
		return a.browseDriveFolder(ctx, credential.AccessToken, parent.token, cursor)
	case "wiki":
		return a.browseWikiNodes(ctx, credential.AccessToken, parent, cursor)
	default:
		return DocumentSourcePage{}, ErrInvalid
	}
}

func (a *LarkAdapter) browseWikiSpaces(ctx context.Context, accessToken, cursor string) (DocumentSourcePage, error) {
	query := url.Values{"page_size": {"50"}}
	if cursor != "" {
		query.Set("page_token", cursor)
	}
	var response struct {
		Code int `json:"code"`
		Data struct {
			Items []struct {
				ID   string `json:"space_id"`
				Name string `json:"name"`
			} `json:"items"`
			PageToken string `json:"page_token"`
			HasMore   bool   `json:"has_more"`
		} `json:"data"`
	}
	if err := a.requestJSON(ctx, http.MethodGet, "/open-apis/wiki/v2/spaces?"+query.Encode(), nil, "", accessToken, &response); err != nil {
		return DocumentSourcePage{}, err
	}
	if response.Code != 0 {
		return DocumentSourcePage{}, larkTreeAPIError(response.Code, "wiki spaces")
	}
	next, err := larkTreePageToken(response.Data.PageToken, response.Data.HasMore, map[string]bool{cursor: true})
	if err != nil {
		return DocumentSourcePage{}, err
	}
	page := DocumentSourcePage{Nodes: []DocumentSourceNode{}, NextCursor: next}
	if cursor == "" {
		page.Nodes = append(page.Nodes, DocumentSourceNode{ID: "drive:", Name: "云空间", Path: "云空间", Kind: "folder", HasChildren: true})
	}
	for _, space := range response.Data.Items {
		if !validLarkToken(space.ID) || strings.TrimSpace(space.Name) == "" {
			return DocumentSourcePage{}, ErrProviderUnavailable
		}
		page.Nodes = append(page.Nodes, DocumentSourceNode{ID: "wiki:" + space.ID, Name: space.Name, Path: safeLarkPathName(space.Name, space.ID), Kind: "space", HasChildren: true, Selectable: true})
	}
	return page, nil
}

func (a *LarkAdapter) browseDriveFolder(ctx context.Context, accessToken, folder, cursor string) (DocumentSourcePage, error) {
	result, err := a.drivePage(ctx, accessToken, folder, cursor)
	if err != nil {
		return DocumentSourcePage{}, err
	}
	page := DocumentSourcePage{Nodes: make([]DocumentSourceNode, 0, len(result.Files))}
	if result.HasMore {
		page.NextCursor = result.NextPageToken
	}
	for _, file := range result.Files {
		if !validLarkToken(file.Token) {
			return DocumentSourcePage{}, ErrProviderUnavailable
		}
		page.Nodes = append(page.Nodes, driveSourceNode(file, "drive:"+folder))
	}
	return page, nil
}

func driveSourceNode(file larkDriveFile, parentID string) DocumentSourceNode {
	node := DocumentSourceNode{ID: "drive:" + file.Token, ParentID: parentID, Name: larkNodeName(file.Name, file.Token), Path: safeLarkPathName(file.Name, file.Token), URL: file.URL, Kind: "document"}
	switch {
	case file.Type == "folder":
		node.Kind, node.HasChildren, node.Selectable = "folder", true, true
	case larkDocumentType(file.Type):
		node.ID, node.Selectable = "docx:"+file.Token, true
	default:
		node.UnsupportedReason = fmt.Sprintf("暂不支持 %s 类型；文档同步仅支持新版文档（docx）。", file.Type)
	}
	return node
}

func (a *LarkAdapter) browseWikiNodes(ctx context.Context, accessToken string, parent larkTreeRoot, cursor string) (DocumentSourcePage, error) {
	result, err := a.wikiPage(ctx, accessToken, parent.spaceID, parent.token, cursor)
	if err != nil {
		return DocumentSourcePage{}, err
	}
	page := DocumentSourcePage{Nodes: make([]DocumentSourceNode, 0, len(result.Items))}
	if result.HasMore {
		page.NextCursor = result.PageToken
	}
	for _, item := range result.Items {
		if item.SpaceID == "" {
			item.SpaceID = parent.spaceID
		}
		if item.ParentNodeToken == "" {
			item.ParentNodeToken = parent.token
		}
		if !validLarkToken(item.NodeToken) || item.SpaceID != parent.spaceID {
			return DocumentSourcePage{}, ErrProviderUnavailable
		}
		page.Nodes = append(page.Nodes, wikiSourceNode(item))
	}
	return page, nil
}

func wikiSourceNode(item wikiNode) DocumentSourceNode {
	parentID := "wiki:" + item.SpaceID
	if item.ParentNodeToken != "" {
		parentID += ":" + item.ParentNodeToken
	}
	node := DocumentSourceNode{ID: "wiki:" + item.SpaceID + ":" + item.NodeToken, ParentID: parentID, Name: larkNodeName(item.Title, item.NodeToken), Path: safeLarkPathName(item.Title, item.NodeToken), Kind: "document", HasChildren: item.HasChild}
	switch {
	case item.ObjType == "folder":
		node.Kind, node.Selectable = "folder", true
	case larkDocumentType(item.ObjType):
		node.Selectable = true
	default:
		node.UnsupportedReason = fmt.Sprintf("暂不支持 %s 类型；可展开后选择其中的新版文档（docx）。", item.ObjType)
	}
	return node
}
