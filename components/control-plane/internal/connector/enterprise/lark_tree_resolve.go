package enterpriseconnector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

func (a *LarkAdapter) ResolveTreeLink(ctx context.Context, credential grantedCredential, rawURL string) (DocumentSourceNode, error) {
	parsed, err := trustedLarkURL(rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	root, err := larkTreeRootRef(rawURL)
	if err != nil {
		return DocumentSourceNode{}, err
	}
	switch root.kind {
	case "wiki":
		item, getErr := a.wikiNode(ctx, credential.AccessToken, root.token)
		if getErr != nil {
			return DocumentSourceNode{}, getErr
		}
		node := wikiSourceNode(item)
		node.URL = "https://" + parsed.Hostname() + "/wiki/" + item.NodeToken
		return node, nil
	case "drive":
		return a.resolveDriveLink(ctx, credential.AccessToken, root.token)
	case "docx":
		metadata, getErr := a.docxMetadata(ctx, credential.AccessToken, root.token)
		if getErr != nil {
			return DocumentSourceNode{}, getErr
		}
		return DocumentSourceNode{ID: "docx:" + root.token, Name: metadata.Title, Path: safeLarkPathName(metadata.Title, root.token), URL: larkTreeDocumentURL(root.host, root.token), Kind: "document", Selectable: true}, nil
	default:
		return DocumentSourceNode{}, ErrInvalid
	}
}

type larkFileMetadata struct {
	Token string `json:"doc_token"`
	Type  string `json:"doc_type"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

func (a *LarkAdapter) fileMetadata(ctx context.Context, accessToken, token, kind string) (larkFileMetadata, error) {
	body, err := json.Marshal(map[string]any{"request_docs": []map[string]string{{"doc_token": token, "doc_type": kind}}, "with_url": true})
	if err != nil {
		return larkFileMetadata{}, err
	}
	var response struct {
		Code int `json:"code"`
		Data struct {
			Metas []larkFileMetadata `json:"metas"`
		} `json:"data"`
	}
	if err = a.requestJSON(ctx, http.MethodPost, "/open-apis/drive/v1/metas/batch_query", bytes.NewReader(body), "application/json; charset=utf-8", accessToken, &response); err != nil {
		return larkFileMetadata{}, err
	}
	if response.Code != 0 {
		return larkFileMetadata{}, larkTreeAPIError(response.Code, "file metadata")
	}
	for _, item := range response.Data.Metas {
		if item.Token == token && item.Type == kind && item.Title != "" {
			return item, nil
		}
	}
	return larkFileMetadata{}, fmt.Errorf("%w: lark source metadata is not readable", ErrProviderUnavailable)
}

func (a *LarkAdapter) resolveDriveLink(ctx context.Context, accessToken, token string) (DocumentSourceNode, error) {
	metadata, err := a.fileMetadata(ctx, accessToken, token, "folder")
	if err != nil {
		return DocumentSourceNode{}, err
	}
	return DocumentSourceNode{ID: "drive:" + token, Name: metadata.Title, Path: safeLarkPathName(metadata.Title, token), URL: metadata.URL, Kind: "folder", HasChildren: true, Selectable: true}, nil
}
