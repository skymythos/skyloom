package cowork

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func artifactEnv(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

func artifactCredentialFiles(t *testing.T) (string, string) {
	dir := t.TempDir()
	id, secret := filepath.Join(dir, "id"), filepath.Join(dir, "secret")
	for path, value := range map[string]string{id: "test-id\n", secret: "test-secret\n"} {
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return id, secret
}

// 没有配置时下载不可用，启动不报错。
func TestCoworkArtifactsDisabledWithoutConfiguration(t *testing.T) {
	t.Parallel()
	artifacts, err := Artifacts(artifactEnv(nil))
	if err != nil || artifacts.Signer != nil || artifacts.Bucket != "" {
		t.Fatalf("artifacts=%+v err=%v", artifacts, err)
	}
}

// 链接的 host 是 PUBLIC_ENDPOINT，所以浏览器可以访问。
func TestCoworkArtifactsSignWithThePublicEndpoint(t *testing.T) {
	t.Parallel()
	id, secret := artifactCredentialFiles(t)
	artifacts, err := Artifacts(artifactEnv(map[string]string{
		"FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT":        "http://localhost:14566",
		"FUSION_AUTOMATION_ARTIFACT_BUCKET":                 "fusion-artifacts",
		"FUSION_AUTOMATION_ARTIFACT_ACCESS_KEY_ID_FILE":     id,
		"FUSION_AUTOMATION_ARTIFACT_SECRET_ACCESS_KEY_FILE": secret,
		"FUSION_AUTOMATION_ARTIFACT_PATH_STYLE":             "true",
	}))
	if err != nil || artifacts.Bucket != "fusion-artifacts" {
		t.Fatalf("artifacts=%+v err=%v", artifacts, err)
	}
	signed, err := artifacts.Signer.PresignGet(t.Context(), "w/runs/r/n/a1/out.txt", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(signed)
	if err != nil || parsed.Host != "localhost:14566" || parsed.Path != "/fusion-artifacts/w/runs/r/n/a1/out.txt" {
		t.Fatalf("url=%s", signed)
	}
}

// 配置不完整或无效时，启动报错。
func TestCoworkArtifactsRejectInvalidConfiguration(t *testing.T) {
	t.Parallel()
	id, secret := artifactCredentialFiles(t)
	base := func() map[string]string {
		return map[string]string{
			"FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT":        "http://localhost:14566",
			"FUSION_AUTOMATION_ARTIFACT_BUCKET":                 "b",
			"FUSION_AUTOMATION_ARTIFACT_ACCESS_KEY_ID_FILE":     id,
			"FUSION_AUTOMATION_ARTIFACT_SECRET_ACCESS_KEY_FILE": secret,
		}
	}
	for name, change := range map[string]func(map[string]string){
		"missing id file": func(env map[string]string) { delete(env, "FUSION_AUTOMATION_ARTIFACT_ACCESS_KEY_ID_FILE") },
		"missing secret file": func(env map[string]string) {
			env["FUSION_AUTOMATION_ARTIFACT_SECRET_ACCESS_KEY_FILE"] = filepath.Join(t.TempDir(), "none")
		},
		"bad path style": func(env map[string]string) { env["FUSION_AUTOMATION_ARTIFACT_PATH_STYLE"] = "maybe" },
		"bad endpoint":   func(env map[string]string) { env["FUSION_AUTOMATION_ARTIFACT_PUBLIC_ENDPOINT"] = "localhost" },
	} {
		t.Run(name, func(t *testing.T) {
			env := base()
			change(env)
			if _, err := Artifacts(artifactEnv(env)); err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
}

// 产物配置无效时，Cowork 不启动。
func TestConfigureCoworkRejectsInvalidArtifactConfiguration(t *testing.T) {
	t.Setenv("FUSION_AUTOMATION_ARTIFACT_BUCKET", "b")
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := Configure(t.Context(), pool, nil); err == nil {
		t.Fatal("expected artifact configuration error")
	}
	t.Setenv("FUSION_AUTOMATION_ARTIFACT_BUCKET", "")

}
