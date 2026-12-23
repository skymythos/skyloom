package operation

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestGeneratedCatalogDescribesBrowserProtocolWithoutExecutingIt(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"browserPreviewControl", "browserPreviewStatus", "skybotSubscriptionCallback", "skybotSubscriptionCancel"} {
		raw, ok := catalog.Describe(id)
		var description struct {
			Operation Definition `json:"operation"`
		}
		if !ok || json.Unmarshal(raw, &description) != nil {
			t.Fatalf("protocol operation %s cannot be described", id)
		}
		if description.Operation.Executable || description.Operation.ProtocolLimitation == "" {
			t.Fatalf("protocol operation %s lost its execution restriction", id)
		}
		if _, _, _, err := catalog.Prepare(id, nil, nil); !errors.Is(err, ErrInvalidOperation) {
			t.Fatalf("protocol operation %s can execute: %v", id, err)
		}
	}
}

func TestCatalogKeepsExecutablePathsStatic(t *testing.T) {
	for _, test := range []struct {
		name       string
		path       string
		executable bool
		invalid    bool
	}{
		{name: "static JSON", path: "/api/v1/example/list", executable: true},
		{name: "documented template", path: "/api/v1/example/{id}", executable: false},
		{name: "executable template", path: "/api/v1/example/{id}", executable: true, invalid: true},
		{name: "executable query", path: "/api/v1/example/list?url=other", executable: true, invalid: true},
		{name: "documented query", path: "/api/v1/example/list?url=other", executable: false, invalid: true},
		{name: "executable fragment", path: "/api/v1/example/list#other", executable: true, invalid: true},
		{name: "documented fragment", path: "/api/v1/example/list#other", executable: false, invalid: true},
		{name: "external path", path: "https://other.test/api/v1/example/list", executable: false, invalid: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := json.Marshal(catalogDocument{Operations: []Definition{{
				OperationID: "exampleList", Method: "GET", Path: test.path, Executable: test.executable,
			}}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = newCatalog(raw)
			if test.invalid {
				if !errors.Is(err, ErrInvalidOperation) {
					t.Fatalf("invalid path accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
