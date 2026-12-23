package mcpgateway

import "testing"

func TestFormatAndParseLarkSharedGroupPurpose(t *testing.T) {
	purpose := FormatLarkSharedGroupPurpose("feishu", "tenant-1", "oc_group_123")
	if purpose != "lark-shared-group:feishu:tenant-1:oc_group_123" {
		t.Fatalf("unexpected purpose: %q", purpose)
	}
	provider, tenantID, groupID, ok := ParseLarkSharedGroupPurpose(purpose)
	if !ok || provider != "feishu" || tenantID != "tenant-1" || groupID != "oc_group_123" {
		t.Fatalf("ParseLarkSharedGroupPurpose = (%q, %q, %q, %v)", provider, tenantID, groupID, ok)
	}
	for _, invalid := range []string{"lark-shared-group:", "lark-shared-group:feishu:tenant", "other", "lark-shared-group::tenant:oc"} {
		if _, _, _, valid := ParseLarkSharedGroupPurpose(invalid); valid {
			t.Fatalf("expected invalid purpose %q to fail", invalid)
		}
	}
	if !ValidLarkEnterpriseBindingPurpose("") || !ValidLarkEnterpriseBindingPurpose(purpose) || ValidLarkEnterpriseBindingPurpose("bad") {
		t.Fatalf("ValidLarkEnterpriseBindingPurpose behaved unexpectedly")
	}
}
