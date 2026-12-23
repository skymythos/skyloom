package mcpendpoint

import "testing"

func TestIsCredentialHeader(t *testing.T) {
	for name, want := range map[string]bool{
		"Authorization": true, "proxy-authorization": true, "Cookie": true,
		"X-Api-Key": true, "X-Auth-Token": true, "X-Client-Secret": true, "Password": true, "X-Session-Id": true, "X-Signature": true, "X-Tenant": false, "Accept": false,
	} {
		if IsCredentialHeader(name) != want {
			t.Errorf("IsCredentialHeader(%q) != %v", name, want)
		}
	}
}

func TestSendsCredentialsInPlaintext(t *testing.T) {
	for name, tc := range map[string]struct {
		url     string
		headers []string
		want    bool
	}{
		"http with credential":    {"http://mcp.svc/mcp", []string{"X-Tenant", "Authorization"}, true},
		"http without credential": {"http://mcp.svc/mcp", []string{"X-Tenant"}, false},
		"http without headers":    {"http://mcp.svc/mcp", nil, false},
		"https with credential":   {"https://mcp.example.com/mcp", []string{"Authorization"}, false},
		"invalid url":             {"://", []string{"Authorization"}, false},
	} {
		if SendsCredentialsInPlaintext(tc.url, tc.headers) != tc.want {
			t.Errorf("%s", name)
		}
	}
}
