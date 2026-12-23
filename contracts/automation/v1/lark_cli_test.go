package automation

import "testing"

func TestLarkCLIRequiresOneLiteralSelection(t *testing.T) {
	for _, node := range []Node{
		{Environment: []EnvironmentVariable{{Name: "FUSION_LARK_CLI_CONNECTIONS", Value: "injected"}}},
		{Environment: []EnvironmentVariable{{Name: "FUSION_LARK_CLI_CONNECTION_ID", Value: "other"}}},
		{LarkConnectionID: " "},
		{LarkConnectionID: "a\x00b"},
		{LarkConnectionID: "a\nb"},
	} {
		if _, err := SelectedLarkCLIConnection(node); err == nil {
			t.Fatal("implicit or overriding CLI credential selection accepted")
		}
	}
	selected, err := SelectedLarkCLIConnection(Node{LarkConnectionID: "conn-a"})
	if err != nil || selected != "conn-a" {
		t.Fatal("explicit selection lost")
	}
	if selected, err = SelectedLarkCLIConnection(Node{}); err != nil || selected != "" {
		t.Fatal("ordinary nodes require no CLI connection")
	}
}
