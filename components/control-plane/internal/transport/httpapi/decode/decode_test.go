package decode

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONBodyRejectsUnknownAndTrailingValues(t *testing.T) {
	for name, body := range map[string]string{
		"unknown":  `{"name":"task","unexpected":true}`,
		"trailing": `{"name":"task"} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json; charset=utf-8")
			var target struct {
				Name string `json:"name"`
			}
			err := JSONBody(request, &target, 1024)
			if !errors.Is(err, ErrInvalidJSON) {
				t.Fatalf("error = %v, want invalid JSON", err)
			}
		})
	}
}

func TestJSONBodyRejectsUnsupportedContentTypeAndOversize(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"task"}`))
	request.Header.Set("Content-Type", "text/plain")
	if err := JSONBody(request, &struct{}{}, 1024); !errors.Is(err, ErrUnsupportedContentType) {
		t.Fatalf("content type error = %v", err)
	}

	request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"long"}`))
	request.Header.Set("Content-Type", "application/json")
	if err := JSONBody(request, &struct{}{}, 4); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
}

func TestJSONBodyDecodesStrictly(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"task"}`))
	request.Header.Set("Content-Type", "application/json")
	var target struct {
		Name string `json:"name"`
	}
	if err := JSONBody(request, &target, 1024); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if target.Name != "task" {
		t.Fatalf("name = %q", target.Name)
	}
}

func TestQueryRejectsUnknownAndRepeatedScalarAndAppliesPaginationDefaults(t *testing.T) {
	spec := Spec{Fields: []Field{{Name: "workspaceId", Required: true}, {Name: "tag", Repeated: true}, {Name: "page"}, {Name: "size"}}}
	for name, test := range map[string]struct {
		rawQuery string
		want     error
	}{
		"unknown":  {rawQuery: "workspaceId=ws-1&extra=value", want: ErrUnknownQueryParameter},
		"repeated": {rawQuery: "workspaceId=ws-1&workspaceId=ws-2", want: ErrRepeatedQueryParameter},
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/?"+test.rawQuery, nil)
			_, err := Query(request, spec)
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}

	values, err := Query(httptest.NewRequest(http.MethodGet, "/?workspaceId=ws-1&tag=a&tag=b", nil), spec)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	page, err := values.Pagination()
	if err != nil {
		t.Fatalf("pagination: %v", err)
	}
	if page.Page != 1 || page.Size != 20 {
		t.Fatalf("page = %#v", page)
	}
	if got := values.Strings("tag"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("tags = %#v", got)
	}
}

func TestPaginationRejectsOutOfRangeValues(t *testing.T) {
	spec := Spec{Fields: []Field{{Name: "page"}, {Name: "size"}}}
	for _, rawQuery := range []string{"page=0", "size=0", "size=101", "page=1.5"} {
		values, err := Query(httptest.NewRequest(http.MethodGet, "/?"+rawQuery, nil), spec)
		if err != nil {
			t.Fatalf("query %q: %v", rawQuery, err)
		}
		if _, err := values.Pagination(); !errors.Is(err, ErrInvalidPagination) {
			t.Fatalf("pagination for %q = %v", rawQuery, err)
		}
	}
}
