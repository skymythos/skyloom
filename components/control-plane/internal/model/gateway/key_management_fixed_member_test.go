package llmgateway

import (
	"errors"
	"strings"
	"testing"
)

func TestFixedMemberBindingAndLabels(t *testing.T) {
	config := keyConfig{KeyManagementStatus: KeyManagementStatus{GatewayID: "gateway", Provider: "apigo", BaseURL: "https://example.test", Scope: "workspace", UserID: "actor"}}
	legacy := "llm-key-management\x00gateway\x00apigo\x00https://example.test\x00workspace\x00actor"
	if config.binding() != legacy {
		t.Fatal("legacy binding changed")
	}
	config.MemberID = "member"
	if config.binding() != legacy+"\x00member" {
		t.Fatal("fixed member is not part of binding")
	}
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	other := config
	other.Provider = "custom"
	if err := other.validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("other provider accepted fixed member: %v", err)
	}
	job := keyReconciliation{config: config, installation: "install-a"}
	d := keyDelivery{gatewayID: "gateway", subjectID: "01234567-89ab-cdef-0123-456789abcdef", generation: 1}
	label := job.label(d)
	if len(label) != 64 || !strings.HasPrefix(label, "fu-"+d.subjectID+"-") || label != job.label(d) {
		t.Fatalf("invalid stable label %q", label)
	}
	d.generation++
	if label == job.label(d) {
		t.Fatal("generation reused label")
	}
	d.generation--
	job.installation = "install-b"
	if label == job.label(d) {
		t.Fatal("installation reused label")
	}
}
