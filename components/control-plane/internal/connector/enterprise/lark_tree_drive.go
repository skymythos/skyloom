package enterpriseconnector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

const maxLarkTreePages = 1000

type larkDriveFile struct {
	Token        string `json:"token"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	ParentToken  string `json:"parent_token"`
	URL          string `json:"url"`
	ModifiedTime string `json:"modified_time"`
	CreatedTime  string `json:"created_time"`
}

type larkDrivePage struct {
	Files         []larkDriveFile `json:"files"`
	NextPageToken string          `json:"next_page_token"`
	HasMore       bool            `json:"has_more"`
}

func (a *LarkAdapter) drivePage(ctx context.Context, accessToken, folder, cursor string) (larkDrivePage, error) {
	query := url.Values{"page_size": {"200"}}
	if folder != "" {
		query.Set("folder_token", folder)
	}
	if cursor != "" {
		query.Set("page_token", cursor)
	}
	var response struct {
		Code int           `json:"code"`
		Data larkDrivePage `json:"data"`
	}
	if err := a.requestJSON(ctx, http.MethodGet, "/open-apis/drive/v1/files?"+query.Encode(), nil, "", accessToken, &response); err != nil {
		return larkDrivePage{}, err
	}
	if response.Code != 0 {
		return larkDrivePage{}, larkTreeAPIError(response.Code, "drive list")
	}
	if response.Data.HasMore && (response.Data.NextPageToken == "" || response.Data.NextPageToken == cursor) {
		return larkDrivePage{}, fmt.Errorf("%w: lark drive pagination stalled", ErrProviderUnavailable)
	}
	return response.Data, nil
}

type driveQueueItem struct{ token, path string }

func (a *LarkAdapter) listDriveTree(ctx context.Context, accessToken string, root larkTreeRoot) ([]documentsync.ProviderDocument, string, error) {
	queue := []driveQueueItem{{token: root.token, path: "root"}}
	folders := map[string]bool{root.token: true}
	values := []documentsync.ProviderDocument{}
	checkpoint := ""
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		files, err := a.driveFolderFiles(ctx, accessToken, current.token)
		if err != nil {
			return nil, "", err
		}
		for _, file := range files {
			filePath := larkTreePath(current.path, file.Name, file.Token)
			if file.Type == "folder" && !folders[file.Token] {
				folders[file.Token] = true
				queue = append(queue, driveQueueItem{token: file.Token, path: filePath})
			} else if larkDocumentType(file.Type) {
				document := driveProviderDocument(file, current.token, filePath, root.host)
				values = append(values, document)
				checkpoint = maxText(checkpoint, document.Revision)
			}
			if len(values)+len(folders) > maxLarkTreeEntries {
				return nil, "", fmt.Errorf("%w: lark tree exceeds %d entries", ErrInvalid, maxLarkTreeEntries)
			}
		}
	}
	return values, checkpoint, nil
}

func (a *LarkAdapter) driveFolderFiles(ctx context.Context, accessToken, folder string) ([]larkDriveFile, error) {
	files := []larkDriveFile{}
	cursor := ""
	seen := map[string]bool{"": true}
	for range maxLarkTreePages {
		result, err := a.drivePage(ctx, accessToken, folder, cursor)
		if err != nil {
			return nil, err
		}
		files = append(files, result.Files...)
		if len(files) > maxLarkTreeEntries {
			return nil, fmt.Errorf("%w: lark folder exceeds %d entries", ErrInvalid, maxLarkTreeEntries)
		}
		cursor, err = larkTreePageToken(result.NextPageToken, result.HasMore, seen)
		if err != nil || !result.HasMore {
			return files, err
		}
	}
	return nil, fmt.Errorf("%w: lark folder exceeded page limit", ErrProviderUnavailable)
}

func driveProviderDocument(file larkDriveFile, parent, filePath, host string) documentsync.ProviderDocument {
	canonical := file.URL
	if canonical == "" {
		canonical = larkTreeDocumentURL(host, file.Token)
	}
	revision := file.ModifiedTime
	if revision == "" {
		revision = file.CreatedTime
	}
	return documentsync.ProviderDocument{ExternalID: file.Token, ParentExternalID: parent, Name: file.Name, Path: filePath + ".md", CanonicalURL: canonical, Revision: revision}
}
