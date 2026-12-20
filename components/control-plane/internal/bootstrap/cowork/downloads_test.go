package cowork

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func envLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

// 签名器的令牌只覆盖 Run 的包，地址默认指向本命名空间的控制面 Service。
func TestCoworkDownloadSignerSignsRunPackages(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("k", 32)
	signer, err := DownloadSigner(envLookup(map[string]string{DownloadTokenKeyEnv: key, downloadNamespaceEnv: "agents"}))
	if err != nil || signer == nil {
		t.Fatal(signer, err)
	}
	fixed := time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC)
	downloads := signer.(downloads)
	downloads.now = func() time.Time { return fixed }
	digest := strings.Repeat("a", 64)
	signed, err := downloads.SignDownloads("automation-run", []string{digest})
	if err != nil || !signed.ExpiresAt.Equal(fixed.Add(defaultDownloadTTL)) {
		t.Fatal(signed, err)
	}
	if signed.URL(digest) != "http://fusion-control-plane.agents.svc.cluster.local:8080/internal/capabilities/"+digest {
		t.Fatal(signed.URL(digest))
	}
	payload, _ := base64.RawURLEncoding.DecodeString(strings.Split(signed.Token, ".")[0])
	var token struct {
		TaskID  string   `json:"taskId"`
		Digests []string `json:"digests"`
	}
	if json.Unmarshal(payload, &token) != nil || token.TaskID != "automation-run" || len(token.Digests) != 1 || token.Digests[0] != digest {
		t.Fatal(string(payload))
	}
	if _, err = downloads.SignDownloads("automation-run", nil); err == nil {
		t.Fatal("empty digest list signed")
	}
}

func TestCoworkDownloadSignerConfiguration(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("k", 32)
	signer, err := DownloadSigner(envLookup(map[string]string{DownloadTokenKeyEnv: "short"}))
	if err != nil || signer != nil {
		t.Fatal("short key must disable signing", signer, err)
	}
	signer, err = DownloadSigner(envLookup(map[string]string{DownloadTokenKeyEnv: key, downloadBaseURLEnv: "https://cp.example/internal/capabilities/", downloadTTLEnv: "2m"}))
	if err != nil || signer.(downloads).baseURL != "https://cp.example/internal/capabilities" || signer.(downloads).ttl != 2*time.Minute {
		t.Fatal(signer, err)
	}
	signer, err = DownloadSigner(envLookup(map[string]string{DownloadTokenKeyEnv: key}))
	if err != nil || !strings.Contains(signer.(downloads).baseURL, ".fusion.svc.") {
		t.Fatal(signer, err)
	}
	for name, values := range map[string]map[string]string{
		"bad url":     {downloadBaseURLEnv: "ftp://cp.example"},
		"query":       {downloadBaseURLEnv: "https://cp.example?token=x"},
		"bad ttl":     {downloadTTLEnv: "soon"},
		"ttl too low": {downloadTTLEnv: "5s"},
	} {
		values[DownloadTokenKeyEnv] = key
		if _, err = DownloadSigner(envLookup(values)); err == nil {
			t.Fatal(name)
		}
	}
}
