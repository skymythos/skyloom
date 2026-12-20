package taskworkspace

import (
	"encoding/json"
	"testing"
)

func TestRequestRejectsMalformedOrAmbiguousRouting(t *testing.T) {
	base := Request{Target: Scope{WorkspaceID: "w", TaskID: "t", WorkNodeID: "build", Attempt: 1, ExecutionGeneration: 2, RuntimeGeneration: 3}, Area: "code", Operation: "read", Payload: json.RawMessage(`{"path":"main.go"}`)}
	cases := map[string]func(*Request){
		"unknown operation": func(r *Request) { r.Operation = "execute" },
		"physical area":     func(r *Request) { r.Area = "/workspace" },
		"missing attempt":   func(r *Request) { r.Target.Attempt = 0 },
		"missing runtime":   func(r *Request) { r.Target.RuntimeGeneration = 0 },
		"trailing payload":  func(r *Request) { r.Payload = json.RawMessage(`{} {}`) },
		"array payload":     func(r *Request) { r.Payload = json.RawMessage(`[]`) },
		"null payload":      func(r *Request) { r.Payload = json.RawMessage(`null`) },
		"invalid payload":   func(r *Request) { r.Payload = json.RawMessage(`{`) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request := base
			mutate(&request)
			if request.Valid() {
				t.Fatal("invalid request admitted")
			}
		})
	}
	for _, operation := range []string{"list", "read", "control", "acquire", "renew", "release", "edit", "status", "reconcile", "changes", "diff", "close_ide"} {
		request := base
		request.Operation = operation
		if !request.Valid() {
			t.Fatalf("known operation %q rejected", operation)
		}
	}
}

func TestResolveRequestNeedsOnlyLogicalIdentityAndEmptyPayload(t *testing.T) {
	request := Request{Target: Scope{WorkspaceID: "w", TaskID: "t", WorkNodeID: "build"}, Area: "inputs", Operation: "resolve", Payload: json.RawMessage(`{}`)}
	if !request.Valid() {
		t.Fatal("resolve requires the not-yet-known current generation")
	}
	for _, area := range []string{"inputs", "code", "artifacts"} {
		request.Area = area
		if !request.Valid() {
			t.Fatalf("logical area %q rejected", area)
		}
	}
	request.Payload = json.RawMessage(`{"path":"../"}`)
	if request.Valid() {
		t.Fatal("resolve admitted a file operation payload")
	}
	request.Payload = json.RawMessage(`{}`)
	request.Target.WorkNodeID = ""
	if request.Valid() {
		t.Fatal("resolve admitted an unidentified stage")
	}
}
