package agentbotv1

import (
	"maps"
	"testing"
)

func TestGitCLIEnvForTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		provider string
		baseURL  string
		apiURL   string
		token    string
		want     map[string]string
	}{
		{
			name:     "github public",
			provider: "github",
			baseURL:  "https://github.com",
			apiURL:   "https://api.github.com",
			token:    "ghp_public_123",
			want: map[string]string{
				"GH_HOST":               "github.com",
				"GH_TOKEN":              "ghp_public_123",
				"GH_PROMPT_DISABLED":    "1",
				"GH_NO_UPDATE_NOTIFIER": "1",
			},
		},
		{
			name:     "github enterprise with port",
			provider: "github",
			baseURL:  "https://GHE.Corp.Com:8443",
			apiURL:   "https://GHE.Corp.Com:8443/api/v3",
			token:    "ghp_ghe_456",
			want: map[string]string{
				"GH_HOST":               "ghe.corp.com:8443",
				"GH_ENTERPRISE_TOKEN":   "ghp_ghe_456",
				"GH_PROMPT_DISABLED":    "1",
				"GH_NO_UPDATE_NOTIFIER": "1",
			},
		},
		{
			name:     "gitlab public",
			provider: "gitlab",
			baseURL:  "https://gitlab.com/",
			apiURL:   "https://gitlab.com/api/v4",
			token:    "glpat_123",
			want: map[string]string{
				"GITLAB_HOST":       "https://gitlab.com",
				"GITLAB_TOKEN":      "glpat_123",
				"GLAB_CHECK_UPDATE": "false",
				"NO_PROMPT":         "1",
			},
		},
		{
			name:     "self hosted gitlab with subpath and separate api host",
			provider: "gitlab",
			baseURL:  "https://code.corp.internal/gitlab/",
			apiURL:   "https://api.code.corp.internal:8443/api/v4",
			token:    "glpat_corp_789",
			want: map[string]string{
				"GITLAB_HOST":       "https://code.corp.internal/gitlab",
				"GITLAB_API_HOST":   "api.code.corp.internal:8443",
				"GITLAB_TOKEN":      "glpat_corp_789",
				"GLAB_CHECK_UPDATE": "false",
				"NO_PROMPT":         "1",
			},
		},
		{name: "empty token rejected", provider: "github", baseURL: "https://github.com", token: "   ", want: nil},
		{name: "newline token rejected", provider: "github", baseURL: "https://github.com", token: "bad\ntoken", want: nil},
		{name: "userinfo url rejected", provider: "github", baseURL: "https://user@github.com", token: "tok", want: nil},
		{name: "unsupported scheme rejected", provider: "gitlab", baseURL: "ssh://gitlab.com", token: "tok", want: nil},
		{name: "http scheme rejected", provider: "github", baseURL: "http://github.com", token: "tok", want: nil},
		{name: "github path scoped url rejected", provider: "github", baseURL: "https://github.com/limited", token: "tok", want: nil},
		{name: "unknown provider rejected", provider: "bitbucket", baseURL: "https://bitbucket.org", token: "tok", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := GitCLIEnvForTarget(tt.provider, tt.baseURL, tt.apiURL, tt.token)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("GitCLIEnvForTarget() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestGitCLIEnvFromCredentials(t *testing.T) {
	t.Parallel()

	t.Run("public github and ghe coexist without GH_HOST", func(t *testing.T) {
		t.Parallel()
		got := GitCLIEnvFromCredentials([]GitCredential{
			{ScopeURL: "https://github.com", Username: "x-access-token", Token: "tok-pub", Provider: "github"},
			{ScopeURL: "https://ghe.corp.com", Username: "x-access-token", Token: "tok-ghe", Provider: "github"},
		})
		want := map[string]string{
			"GH_TOKEN":              "tok-pub",
			"GH_ENTERPRISE_TOKEN":   "tok-ghe",
			"GH_PROMPT_DISABLED":    "1",
			"GH_NO_UPDATE_NOTIFIER": "1",
		}
		if !maps.Equal(got, want) {
			t.Fatalf("got = %#v, want %#v", got, want)
		}
	})

	t.Run("multiple GHE fail closed while single gitlab succeeds", func(t *testing.T) {
		t.Parallel()
		got := GitCLIEnvFromCredentials([]GitCredential{
			{ScopeURL: "https://ghe1.corp.com", Username: "x-access-token", Token: "tok-1", Provider: "github"},
			{ScopeURL: "https://ghe2.corp.com", Username: "x-access-token", Token: "tok-2", Provider: "github"},
			{ScopeURL: "https://gitlab.corp.com", Username: "oauth2", Token: "tok-gl", Provider: "gitlab"},
		})
		want := map[string]string{
			"GITLAB_HOST":       "https://gitlab.corp.com",
			"GITLAB_TOKEN":      "tok-gl",
			"GLAB_CHECK_UPDATE": "false",
			"NO_PROMPT":         "1",
		}
		if !maps.Equal(got, want) {
			t.Fatalf("got = %#v, want %#v", got, want)
		}
	})

	t.Run("multiple gitlab fail closed", func(t *testing.T) {
		t.Parallel()
		got := GitCLIEnvFromCredentials([]GitCredential{
			{ScopeURL: "https://gitlab.com", Username: "oauth2", Token: "tok-1", Provider: "gitlab"},
			{ScopeURL: "https://gitlab.corp.com", Username: "oauth2", Token: "tok-2", Provider: "gitlab"},
		})
		if got != nil {
			t.Fatalf("expected nil on ambiguous gitlab credentials, got %#v", got)
		}
	})

	t.Run("legacy credential without provider does not guess unknown self-hosted", func(t *testing.T) {
		t.Parallel()
		got := GitCLIEnvFromCredentials([]GitCredential{
			{ScopeURL: "https://git.internal.example", Username: "x-access-token", Token: "tok-unknown"},
			{ScopeURL: "https://gitlab.com", Username: "oauth2", Token: "tok-gl"},
		})
		want := map[string]string{
			"GITLAB_HOST":       "https://gitlab.com",
			"GITLAB_TOKEN":      "tok-gl",
			"GLAB_CHECK_UPDATE": "false",
			"NO_PROMPT":         "1",
		}
		if !maps.Equal(got, want) {
			t.Fatalf("got = %#v, want %#v", got, want)
		}
	})

	t.Run("path scoped github credential ignored without polluting valid GHE", func(t *testing.T) {
		t.Parallel()
		got := GitCLIEnvFromCredentials([]GitCredential{
			{ScopeURL: "https://github.com/limited", Username: "x-access-token", Token: "tok-scoped", Provider: "github"},
			{ScopeURL: "https://ghe.corp.internal", Username: "x-access-token", Token: "tok-ghe", Provider: "github"},
		})
		want := map[string]string{
			"GH_HOST":               "ghe.corp.internal",
			"GH_ENTERPRISE_TOKEN":   "tok-ghe",
			"GH_PROMPT_DISABLED":    "1",
			"GH_NO_UPDATE_NOTIFIER": "1",
		}
		if !maps.Equal(got, want) {
			t.Fatalf("got = %#v, want %#v", got, want)
		}
	})
}

func TestIsManagedGitCLIEnvVar(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"GH_TOKEN", "gh_enterprise_token", "GH_HOST", "GH_PROMPT_DISABLED",
		"GH_NO_UPDATE_NOTIFIER", "GITHUB_TOKEN", "GITHUB_ENTERPRISE_TOKEN",
		"GITLAB_TOKEN", "GITLAB_HOST", "GITLAB_API_HOST", "GITLAB_URI",
		"GLAB_CHECK_UPDATE", "glab_custom",
	} {
		if !IsManagedGitCLIEnvVar(name) {
			t.Fatalf("expected %q to be managed", name)
		}
	}
	for _, name := range []string{"", "PATH", "HOME", "GIT_AUTHOR_NAME", "NO_PROMPT"} {
		if IsManagedGitCLIEnvVar(name) {
			t.Fatalf("expected %q not to be managed", name)
		}
	}
}
