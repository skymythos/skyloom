package imgateway

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// assertDiagnosticContract 校验通道诊断的单行、长度与 UTF-8 合同。
func assertDiagnosticContract(t *testing.T, got string) {
	t.Helper()
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("diagnostic is not single-line: %q", got)
	}
	if len(got) > 200 {
		t.Fatalf("diagnostic exceeds 200 bytes: bytes=%d value=%q", len(got), got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("diagnostic is not valid UTF-8: %q", got)
	}
}

func TestSanitizeChannelErrorRedactsURLUserinfoAndQueryCredentials(t *testing.T) {
	t.Parallel()
	const probe = "https://demo-user:demo-pass@example.invalid/rpc?api_key=demo-key"
	err := errors.New(`post "` + probe + `": dial tcp: lookup example.invalid: no such host`)
	got := SanitizeChannelError(err)
	for _, secret := range []string{"demo-user", "demo-pass", "demo-key"} {
		if strings.Contains(got, secret) {
			t.Fatalf("credential %q leaked in diagnostic: %q", secret, got)
		}
	}
	if !strings.Contains(got, "example.invalid") {
		t.Fatalf("diagnostic lost the request host: %q", got)
	}
	t.Logf("sanitized=%q", got)
	assertDiagnosticContract(t, got)
}

func TestSanitizeChannelErrorRedactsBoundedCredentialExamples(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		absent []string
	}{
		{
			name:   "userinfo and multiple query parameters",
			err:    errors.New("https://alice:pa%24%24@api.example.test/v1?api_key=key-123&signature=sig-456&region=cn"),
			absent: []string{"alice", "pa%24%24", "key-123", "sig-456"},
		},
		{
			name:   "password and api_key assignments outside a URL",
			err:    errors.New("request failed api_key=key-123 password=hunter2"),
			absent: []string{"key-123", "hunter2"},
		},
		{
			name:   "userinfo with invalid percent escape",
			err:    errors.New("https://bob:p%zz@api.example.test/v1?api_key=key-123"),
			absent: []string{"bob", "p%zz", "key-123"},
		},
		{
			name:   "userinfo without query",
			err:    errors.New("GET https://carol:carol-pass@api.example.test/v1 failed"),
			absent: []string{"carol"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SanitizeChannelError(tc.err)
			for _, secret := range tc.absent {
				if strings.Contains(got, secret) {
					t.Fatalf("credential %q leaked in diagnostic: %q", secret, got)
				}
			}
			assertDiagnosticContract(t, got)
		})
	}
}

func TestSanitizeChannelErrorKeepsNonSensitiveQuery(t *testing.T) {
	t.Parallel()
	got := SanitizeChannelError(errors.New("GET https://dave:dave-pass@api.example.test/v1?api_key=key-123&region=cn failed"))
	for _, secret := range []string{"dave", "dave-pass", "key-123"} {
		if strings.Contains(got, secret) {
			t.Fatalf("credential %q leaked in diagnostic: %q", secret, got)
		}
	}
	if !strings.Contains(got, "region=cn") {
		t.Fatalf("diagnostic lost the non-sensitive parameter: %q", got)
	}
	assertDiagnosticContract(t, got)
}

func TestSanitizeChannelErrorKeepsNonSensitiveURL(t *testing.T) {
	t.Parallel()
	const diagnostic = "request to https://api.example.test/rpc?region=cn failed"
	if got := SanitizeChannelError(errors.New(diagnostic)); got != diagnostic {
		t.Fatalf("sanitized=%q want=%q", got, diagnostic)
	}
}

func TestSanitizeChannelErrorKeepsUTF8BoundaryForLongChinese(t *testing.T) {
	t.Parallel()
	got := SanitizeChannelError(errors.New(strings.Repeat("错", 120)))
	t.Logf("bytes=%d valid_utf8=%v", len(got), utf8.ValidString(got))
	assertDiagnosticContract(t, got)
	if got == "" {
		t.Fatal("diagnostic is empty")
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncated diagnostic is not valid UTF-8: %q", got)
	}
	if strings.ContainsRune(got, utf8.RuneError) {
		t.Fatalf("truncation produced a replacement rune: %q", got)
	}
}

func TestSanitizeChannelErrorBoundedInvariants(t *testing.T) {
	t.Parallel()
	// 有界样例不变量：不是形式化证明，只覆盖列出的凭据形态。
	probes := []string{
		"post \"https://u1:p1@host.example/rpc?api_key=k1&signature=s1\": no such host",
		"post \"http://u2:p2@host.example/rpc?password=p2&region=cn\": timeout",
		"api_key=k3 password=p3 secret_key=s3",
		"https://u4:p4@host.example/" + strings.Repeat("长", 200),
		strings.Repeat("错", 300) + " api_key=k5",
	}
	for _, probe := range probes {
		got := SanitizeChannelError(errors.New(probe))
		assertDiagnosticContract(t, got)
		lower := strings.ToLower(got)
		for _, secret := range []string{"u1", "p1", "k1", "s1", "u2", "p2", "k3", "p3", "s3", "p4", "k5"} {
			if strings.Contains(lower, secret) {
				t.Fatalf("credential %q leaked for probe %q: %q", secret, probe, got)
			}
		}
	}
}

func TestSanitizeChannelErrorWithholdsSensitiveAssignments(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		`request failed api_key="review-canary-key"`,
		`request failed password='review-canary-pass'`,
		`provider response: {"password":"review-canary-pass"}`,
		`provider response: {'api_key': 'review-canary-key'}`,
		`request failed api_key="review-canary-key\" continued value"`,
		`request failed api_key="review-canary-key`,
		`request failed password=review-canary-pass`,
	} {
		t.Run(input, func(t *testing.T) {
			got := SanitizeChannelError(errors.New(input))
			if got != "provider error (details withheld)" {
				t.Fatalf("sensitive assignment must be withheld, got %q", got)
			}
			assertDiagnosticContract(t, got)
		})
	}
}

func TestSanitizeChannelErrorDropsURLFragments(t *testing.T) {
	t.Parallel()
	cases := []struct {
		url  string
		want string
	}{
		{"https://api.example.test/callback#review-canary-fragment?region=cn", "https://api.example.test/callback"},
		{"https://api.example.test/callback?region=cn#review-canary-fragment?other=value", "https://api.example.test/callback?region=cn"},
		{"https://api.example.test/callback#review-canary-fragment", "https://api.example.test/callback"},
	}
	for _, tc := range cases {
		t.Run(tc.url, func(t *testing.T) {
			got := SanitizeChannelError(errors.New("GET " + tc.url + " failed"))
			if want := "GET " + tc.want + " failed"; got != want {
				t.Fatalf("sanitized=%q want=%q", got, want)
			}
			assertDiagnosticContract(t, got)
		})
	}
}
