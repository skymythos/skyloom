package skybotplan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

var modelSlug = regexp.MustCompile(`^[a-zA-Z0-9_.:/-]{1,160}$`)

// Model 表示 OpenAI 授权账号目录中的一个可选模型。
type Model struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Models 查询当前授权人实际可用于选择的订阅模型。
func Models(ctx context.Context, auth *Authorization) ([]Model, error) {
	var models []Model
	err := auth.WithAccess(ctx, func(token string) error {
		var err error
		models, err = fetchModels(ctx, auth.StreamClient(), token)
		return err
	})
	return models, err
}

func fetchModels(ctx context.Context, client *http.Client, token string) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, planResource+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Originator", applicationName)
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ChatGPT model catalog request: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ChatGPT model catalog returned HTTP %d", res.StatusCode)
	}
	return decodeModels(res.Body)
}

func decodeModels(body io.Reader) ([]Model, error) {
	var catalog struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&catalog); err != nil || catalog.Models == nil {
		return nil, errors.New("ChatGPT returned an invalid model catalog")
	}
	result := make([]Model, 0, len(catalog.Models))
	seen := make(map[string]bool)
	for _, published := range catalog.Models {
		if published.Visibility == "list" && modelSlug.MatchString(published.Slug) && !seen[published.Slug] {
			result = append(result, Model{ID: published.Slug, DisplayName: published.DisplayName})
			seen[published.Slug] = true
		}
	}
	return result, nil
}
