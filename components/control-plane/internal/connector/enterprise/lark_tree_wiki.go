package enterpriseconnector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

type wikiNode struct {
	SpaceID         string `json:"space_id"`
	NodeToken       string `json:"node_token"`
	ObjToken        string `json:"obj_token"`
	ObjType         string `json:"obj_type"`
	ParentNodeToken string `json:"parent_node_token"`
	Title           string `json:"title"`
	HasChild        bool   `json:"has_child"`
	ObjEditTime     string `json:"obj_edit_time"`
}

type larkWikiPage struct {
	Items     []wikiNode `json:"items"`
	PageToken string     `json:"page_token"`
	HasMore   bool       `json:"has_more"`
}

func (a *LarkAdapter) wikiNode(ctx context.Context, accessToken, token string) (wikiNode, error) {
	query := url.Values{"token": {token}}
	var response struct {
		Code int `json:"code"`
		Data struct {
			Node wikiNode `json:"node"`
		} `json:"data"`
	}
	if err := a.requestJSON(ctx, http.MethodGet, "/open-apis/wiki/v2/spaces/get_node?"+query.Encode(), nil, "", accessToken, &response); err != nil {
		return wikiNode{}, err
	}
	if response.Code != 0 {
		return wikiNode{}, larkTreeAPIError(response.Code, "wiki node")
	}
	if !validLarkToken(response.Data.Node.SpaceID) || !validLarkToken(response.Data.Node.NodeToken) {
		return wikiNode{}, fmt.Errorf("%w: lark wiki node identity missing", ErrProviderUnavailable)
	}
	return response.Data.Node, nil
}

func (a *LarkAdapter) wikiPage(ctx context.Context, accessToken, spaceID, parentID, cursor string) (larkWikiPage, error) {
	query := url.Values{"page_size": {"50"}}
	if parentID != "" {
		query.Set("parent_node_token", parentID)
	}
	if cursor != "" {
		query.Set("page_token", cursor)
	}
	var response struct {
		Code int          `json:"code"`
		Data larkWikiPage `json:"data"`
	}
	endpoint := "/open-apis/wiki/v2/spaces/" + url.PathEscape(spaceID) + "/nodes?" + query.Encode()
	if err := a.requestJSON(ctx, http.MethodGet, endpoint, nil, "", accessToken, &response); err != nil {
		return larkWikiPage{}, err
	}
	if response.Code != 0 {
		return larkWikiPage{}, larkTreeAPIError(response.Code, "wiki list")
	}
	if response.Data.HasMore && (response.Data.PageToken == "" || response.Data.PageToken == cursor) {
		return larkWikiPage{}, fmt.Errorf("%w: lark wiki pagination stalled", ErrProviderUnavailable)
	}
	return response.Data, nil
}

func (a *LarkAdapter) wikiChildren(ctx context.Context, accessToken, space, parent string) ([]wikiNode, error) {
	values := []wikiNode{}
	cursor := ""
	seen := map[string]bool{"": true}
	for range maxLarkTreePages {
		result, err := a.wikiPage(ctx, accessToken, space, parent, cursor)
		if err != nil {
			return nil, err
		}
		if err = normalizeWikiChildren(result.Items, space, parent); err != nil {
			return nil, err
		}
		values = append(values, result.Items...)
		if len(values) > maxLarkTreeEntries {
			return nil, fmt.Errorf("%w: lark wiki exceeds %d entries", ErrInvalid, maxLarkTreeEntries)
		}
		cursor, err = larkTreePageToken(result.PageToken, result.HasMore, seen)
		if err != nil || !result.HasMore {
			return values, err
		}
	}
	return nil, fmt.Errorf("%w: lark wiki exceeded page limit", ErrProviderUnavailable)
}

type wikiQueueItem struct {
	node wikiNode
	path string
}

func (a *LarkAdapter) wikiTreeStart(ctx context.Context, accessToken string, root larkTreeRoot) ([]wikiQueueItem, error) {
	if root.token == "" {
		nodes, err := a.wikiChildren(ctx, accessToken, root.spaceID, "")
		return wikiQueueChildren(nodes, root.spaceID, "root"), err
	}
	node, err := a.wikiNode(ctx, accessToken, root.token)
	if err != nil {
		return nil, err
	}
	if root.spaceID != "" && root.spaceID != node.SpaceID {
		return nil, ErrInvalid
	}
	return []wikiQueueItem{{node: node, path: "root"}}, nil
}

func wikiQueueChildren(nodes []wikiNode, spaceID, parentPath string) []wikiQueueItem {
	values := make([]wikiQueueItem, 0, len(nodes))
	for _, node := range nodes {
		if node.SpaceID == "" {
			node.SpaceID = spaceID
		}
		values = append(values, wikiQueueItem{node: node, path: larkTreePath(parentPath, node.Title, node.NodeToken)})
	}
	return values
}

func (a *LarkAdapter) listWikiTree(ctx context.Context, accessToken string, root larkTreeRoot) ([]documentsync.ProviderDocument, string, error) {
	queue, err := a.wikiTreeStart(ctx, accessToken, root)
	if err != nil {
		return nil, "", err
	}
	values := []documentsync.ProviderDocument{}
	seen := map[string]bool{}
	checkpoint := ""
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if seen[current.node.NodeToken] {
			continue
		}
		if !validLarkToken(current.node.NodeToken) {
			return nil, "", ErrProviderUnavailable
		}
		seen[current.node.NodeToken] = true
		if larkDocumentType(current.node.ObjType) && validLarkToken(current.node.ObjToken) {
			values = append(values, wikiProviderDocument(current, root.host))
			checkpoint = maxText(checkpoint, current.node.ObjEditTime)
		}
		children, listErr := a.wikiDescendants(ctx, accessToken, current)
		if listErr != nil {
			return nil, "", listErr
		}
		queue = append(queue, children...)
		if len(seen)+len(queue) > maxLarkTreeEntries {
			return nil, "", fmt.Errorf("%w: lark tree exceeds %d entries", ErrInvalid, maxLarkTreeEntries)
		}
	}
	return values, checkpoint, nil
}

func wikiProviderDocument(item wikiQueueItem, host string) documentsync.ProviderDocument {
	node := item.node
	return documentsync.ProviderDocument{ExternalID: node.ObjToken, ParentExternalID: node.ParentNodeToken, Name: larkNodeName(node.Title, node.NodeToken), Path: item.path + ".md", CanonicalURL: larkTreeDocumentURL(host, node.ObjToken), Revision: node.ObjEditTime}
}

func normalizeWikiChildren(nodes []wikiNode, space, parent string) error {
	for index := range nodes {
		if nodes[index].SpaceID == "" {
			nodes[index].SpaceID = space
		}
		if nodes[index].ParentNodeToken == "" {
			nodes[index].ParentNodeToken = parent
		}
		if nodes[index].SpaceID != space {
			return ErrProviderUnavailable
		}
	}
	return nil
}

func (a *LarkAdapter) wikiDescendants(ctx context.Context, accessToken string, current wikiQueueItem) ([]wikiQueueItem, error) {
	if !current.node.HasChild {
		return nil, nil
	}
	nodes, err := a.wikiChildren(ctx, accessToken, current.node.SpaceID, current.node.NodeToken)
	if err != nil {
		return nil, err
	}
	return wikiQueueChildren(nodes, current.node.SpaceID, current.path), nil
}
