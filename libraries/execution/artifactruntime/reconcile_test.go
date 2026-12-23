package artifactruntime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReconcileRequestEncodeDecode(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("a", 64)
	empty := ReconcileRequest{
		Revision:      1,
		DesiredDigest: digest,
		Payload:       Payload{EnvironmentID: DefaultEnvironmentID},
	}
	raw, err := EncodeReconcileRequest(empty)
	if err != nil {
		t.Fatalf("encode empty reconcile request: %v", err)
	}
	decoded, err := DecodeReconcileRequest(raw)
	if err != nil || decoded.Revision != 1 || decoded.DesiredDigest != digest {
		t.Fatalf("decoded=%+v err=%v", decoded, err)
	}

	withItem := ReconcileRequest{
		Revision:      2,
		DesiredDigest: digest,
		Payload: Payload{
			EnvironmentID: DefaultEnvironmentID,
			Configurations: []Configuration{{
				Name:       "weather-mcp",
				Binding:    Binding{Kind: "mcp", ID: "mcp-1", Version: "1.0.0", TemplateVersion: "1.0.0"},
				SnapshotID: "snap-1",
				Digest:     digest,
				Content:    json.RawMessage(`{"mcpServers":{"default":{"url":"https://mcp.example"}}}`),
			}},
		},
	}
	raw, err = EncodeReconcileRequest(withItem)
	if err != nil {
		t.Fatalf("encode item reconcile request: %v", err)
	}
	if strings.Contains(string(raw), "allowedTools") {
		t.Fatalf("reconcile request with nil allowedTools must omit allowedTools for runtime backwards compatibility: %s", raw)
	}
	decoded, err = DecodeReconcileRequest(raw)
	if err != nil || len(decoded.Payload.Configurations) != 1 || decoded.Payload.Configurations[0].Name != "weather-mcp" {
		t.Fatalf("decoded item=%+v err=%v", decoded, err)
	}
}

func TestReconcileRequestRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	validDigest := strings.Repeat("b", 64)
	cases := []ReconcileRequest{
		{Revision: 0, DesiredDigest: validDigest, Payload: Payload{EnvironmentID: DefaultEnvironmentID}},
		{Revision: 1, DesiredDigest: "not-hex", Payload: Payload{EnvironmentID: DefaultEnvironmentID}},
		{Revision: 1, DesiredDigest: validDigest, Payload: Payload{EnvironmentID: ""}},
	}
	for _, tc := range cases {
		if _, err := EncodeReconcileRequest(tc); err == nil {
			t.Fatalf("expected invalid request error for %+v", tc)
		}
	}
	if _, err := DecodeReconcileRequest([]byte(`{"revision":1,"desiredDigest":"` + validDigest + `","payload":{"environmentId":"default"},"unknown":true}`)); err == nil {
		t.Fatal("expected unknown field error")
	}
}
