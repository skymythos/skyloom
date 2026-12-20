package diagnostics

import (
	"encoding/hex"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// Bootstrap 为创建流程生成公开身份环境变量及经 SecretLease 投影的引导材料。
// 例如 task/job-1/2 → kind/id/generation JSON 公开变量，以及包含根证书和
// BOOTSTRAP_KEY 十六进制值的 SecretMaterial；证书沿用现有材料投影策略，私钥不离开控制面。
// 无效身份返回错误且不生成部分材料；调用者不得把 SecretMaterial 合入公开 Environment。
func (s *Service) Bootstrap(identity sandboxidentity.Identity) ([]sandbox.EnvVar, sandbox.SecretMaterial, error) {
	root, key, err := s.Provision(identity)
	if err != nil {
		return nil, nil, err
	}
	encoded, err := json.Marshal(struct {
		Kind       string `json:"kind"`
		ID         string `json:"id"`
		Generation uint64 `json:"generation"`
	}{identity.Kind, identity.ID, identity.Generation})
	if err != nil {
		return nil, nil, err
	}
	environment := []sandbox.EnvVar{{Name: EnvIdentityJSON, Value: string(encoded)}}
	material := sandbox.SecretMaterial{EnvRootPEM: root, EnvBootstrapKey: []byte(hex.EncodeToString(key))}
	return environment, material, nil
}
