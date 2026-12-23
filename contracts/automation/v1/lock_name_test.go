package automation

import (
	"encoding/json"
	"strings"
	"testing"
)

// 锁的名称进入新 revision 的摘要；没有名称的旧锁编码不变，所以旧 revision 仍能校验。
func TestCapabilityLockNameIsOptional(t *testing.T) {
	skill := "skill/" + testAsset + "@1.0.0"
	def := testDefinition()
	def.Graph.WorkNodes[0].Capabilities = []string{skill}
	digest := strings.Repeat("a", 64)
	named, err := Freeze(def, []Capability{{Kind: CapabilitySkill, Ref: skill, SHA256: digest, Name: "notes"}})
	if err != nil || Verify(named) != nil {
		t.Fatal(err)
	}
	unnamed, err := Freeze(def, []Capability{{Kind: CapabilitySkill, Ref: skill, SHA256: digest}})
	if err != nil || Verify(unnamed) != nil || unnamed.Digest == named.Digest {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(unnamed.Capabilities[0])
	if strings.Contains(string(raw), "name") {
		t.Fatal(string(raw))
	}
}
