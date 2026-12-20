package cliproxy

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// 在返回搜索命中之前，逐条证明 meta_data.message_id 属于原群；过滤参数本身不是证据。
func (c *Client) verifySearchResults(ctx context.Context, access Access, body []byte) error {
	page, err := decodePage(body)
	if err != nil {
		return err
	}
	if *page.Code != 0 {
		return nil
	}
	ids, err := searchIDs(page.Data.Items)
	if err != nil || len(ids) == 0 {
		return err
	}
	query := url.Values{}
	for id := range ids {
		query.Add("message_ids", id)
	}
	req, err := providerRequest(ctx, access.Provider, http.MethodGet, nil)
	if err != nil {
		return err
	}
	req.URL.Path = "/open-apis/im/v1/messages/mget"
	req.URL.RawQuery = query.Encode()
	response, err := c.Do(ctx, access, req)
	if err != nil {
		return err
	}
	details, err := decodePage(response.Body)
	if err != nil {
		return err
	}
	return verifyMessageIDs(details, ids, access.GroupChatID)
}
func searchIDs(items []message) (map[string]bool, error) {
	if items == nil || len(items) > 50 {
		return nil, ErrForbidden
	}
	ids := make(map[string]bool, len(items))
	for _, item := range items {
		id := item.MetaData.MessageID
		if !strings.HasPrefix(id, "om_") || len(id) > 256 {
			return nil, ErrForbidden
		}
		if _, exists := ids[id]; exists {
			return nil, ErrForbidden
		}
		ids[id] = false
	}
	return ids, nil
}
func verifyMessageIDs(page messagePage, ids map[string]bool, group string) error {
	if *page.Code != 0 || len(page.Data.Items) != len(ids) {
		return ErrForbidden
	}
	for _, item := range page.Data.Items {
		seen, ok := ids[item.MessageID]
		if !ok || seen || item.ChatID != group {
			return ErrForbidden
		}
		ids[item.MessageID] = true
	}
	return nil
}
