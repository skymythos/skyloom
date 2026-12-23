package skybotplan

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestModelCatalogKeepsOnlySelectableModelsInServerOrder(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != planResource+"/models" || req.Header.Get("Authorization") != "Bearer plan" {
			t.Error("unexpected model catalog request")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"models":[{"slug":"second","visibility":"list","display_name":"Second"},{"slug":"hidden","visibility":"hidden"},{"slug":"first","visibility":"list","display_name":"First"},{"slug":"first","visibility":"list"}]}`)),
		}, nil
	})}
	result, err := fetchModels(t.Context(), client, "plan")
	if err != nil || len(result) != 2 || result[0] != (Model{ID: "second", DisplayName: "Second"}) || result[1].ID != "first" {
		t.Fatalf("unexpected catalog %v, %v", result, err)
	}
	if _, err := decodeModels(strings.NewReader(`{"data":[]}`)); err == nil {
		t.Error("expected failure for a non-subscription catalog")
	}
}
