package cowork

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	requirementsnapshot "github.com/SkyMythos-ai/fusion-harness/libraries/execution/requirementsnapshot"
)

// Artifacts 从 FUSION_AUTOMATION_ARTIFACT_* 变量构造产物下载的签名器。
// 签名器只用于预签名，并使用 PUBLIC_ENDPOINT，所以链接的 host 是浏览器可以访问的地址，
// 不是集群内的服务地址。BUCKET 必须与 Worker 的设置相同。
// PUBLIC_ENDPOINT 和 BUCKET 都没有配置时，产物下载不可用。访问密钥只从文件读取。
func Artifacts(lookup func(string) (string, bool)) (agentsservice.Artifacts, error) {
	get := func(name string) string {
		value, _ := lookup("FUSION_AUTOMATION_ARTIFACT_" + name)
		return strings.TrimSpace(value)
	}
	config := requirementsnapshot.S3Config{Endpoint: get("PUBLIC_ENDPOINT"), Bucket: get("BUCKET"), Region: get("REGION")}
	if config.Endpoint == "" && config.Bucket == "" {
		return agentsservice.Artifacts{}, nil
	}
	var err error
	if config.AccessKeyID, err = readArtifactCredential(get("ACCESS_KEY_ID_FILE")); err != nil {
		return agentsservice.Artifacts{}, err
	}
	if config.SecretAccessKey, err = readArtifactCredential(get("SECRET_ACCESS_KEY_FILE")); err != nil {
		return agentsservice.Artifacts{}, err
	}
	if raw := get("PATH_STYLE"); raw != "" {
		if config.UsePathStyle, err = strconv.ParseBool(raw); err != nil {
			return agentsservice.Artifacts{}, fmt.Errorf("FUSION_AUTOMATION_ARTIFACT_PATH_STYLE must be a boolean")
		}
	}
	signer, err := requirementsnapshot.NewS3Store(config)
	if err != nil {
		return agentsservice.Artifacts{}, fmt.Errorf("configure Automation artifact signer: %w", err)
	}
	return agentsservice.Artifacts{Signer: signer, Bucket: config.Bucket}, nil
}

// readArtifactCredential 读取一个凭据文件。错误文本不包含文件内容。
func readArtifactCredential(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("automation artifact credential files are required")
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("read Automation artifact credential file: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}
