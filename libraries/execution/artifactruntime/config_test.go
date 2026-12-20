package artifactruntime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPrivatePayloadAndPublicEvidence(t *testing.T) {
	payload := Payload{EnvironmentID: "dev", Configurations: []Configuration{{Binding: Binding{Kind: "mcp", ID: "tools", Version: "1", TemplateVersion: "2"}, SnapshotID: "s1", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{"token":"secret"}`)}}}
	encoded, err := Encode(payload)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(encoded)
	if err != nil || decoded.Configurations[0].SnapshotID != "s1" {
		t.Fatal("payload round trip")
	}
	evidence, _ := json.Marshal(decoded.Snapshots())
	if strings.Contains(string(evidence), "secret") || strings.Contains(string(evidence), "content") {
		t.Fatal("secret evidence")
	}
	for _, bad := range [][]byte{append(encoded, []byte("{}")...), []byte(`{"environmentId":"dev","configurations":[],"extra":"x"}`), []byte(strings.Repeat("x", MaxPayloadBytes+1))} {
		if _, err := Decode(bad); err == nil {
			t.Fatal("invalid runtime payload accepted")
		}
	}
	payload.Configurations = append(payload.Configurations, payload.Configurations[0])
	encoded, _ = Encode(payload)
	if _, err := Decode(encoded); err == nil {
		t.Fatal("duplicate binding accepted")
	}

	// 验证 AllowedTools == nil 编码时省略键（兼容未升级运行时），空切片 [] 保留键以区分禁用全部。
	if rawDefault, err := Encode(payload); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(rawDefault), "allowedTools") {
		t.Fatalf("nil allowedTools should be omitted from JSON, got %s", rawDefault)
	}
	emptyScope := Payload{EnvironmentID: "dev", Configurations: []Configuration{{Binding: Binding{Kind: "mcp", ID: "tools", Version: "1", TemplateVersion: "2", AllowedTools: []string{}}, SnapshotID: "s1", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{}`)}}}
	encodedEmpty, err := Encode(emptyScope)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encodedEmpty), `"allowedTools":[]`) {
		t.Fatalf("empty allowedTools slice should be encoded as []: %s", encodedEmpty)
	}
	decodedEmpty, err := Decode(encodedEmpty)
	if err != nil || decodedEmpty.Configurations[0].Binding.AllowedTools == nil || len(decodedEmpty.Configurations[0].Binding.AllowedTools) != 0 {
		t.Fatalf("empty allowedTools lost nil distinction: %+v err=%v", decodedEmpty, err)
	}
	cloned := CloneSelection(&Selection{EnvironmentID: "dev", Artifacts: []Binding{decodedEmpty.Configurations[0].Binding}})
	if cloned.Artifacts[0].AllowedTools == nil || len(cloned.Artifacts[0].AllowedTools) != 0 {
		t.Fatalf("CloneSelection lost empty slice: %+v", cloned.Artifacts[0].AllowedTools)
	}
	badSkill := Payload{EnvironmentID: "dev", Configurations: []Configuration{{Binding: Binding{Kind: "skill", ID: "s", Version: "1", TemplateVersion: "2", AllowedTools: []string{"read"}}, SnapshotID: "s1", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{}`)}}}
	if encBad, _ := Encode(badSkill); func() error { _, e := Decode(encBad); return e }() == nil {
		t.Fatal("non-mcp binding accepted allowedTools")
	}
	badTool := Payload{EnvironmentID: "dev", Configurations: []Configuration{{Binding: Binding{Kind: "mcp", ID: "tools", Version: "1", TemplateVersion: "2", AllowedTools: []string{"bad name"}}, SnapshotID: "s1", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{}`)}}}
	if encBad, _ := Encode(badTool); func() error { _, e := Decode(encBad); return e }() == nil {
		t.Fatal("invalid tool name accepted")
	}
}
