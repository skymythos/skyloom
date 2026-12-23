package mcpgateway

import (
	"encoding/json"
	"strings"
)

// TransformOAuthSecrets 只遍历 MCP 定义中的 OAuth ClientSecret 字段，不按任意字段名猜测密钥。
func TransformOAuthSecrets(raw json.RawMessage, transform func(string, string) (string, error)) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	if document["mcpServers"] == nil {
		return raw, nil
	}
	var servers map[string]map[string]json.RawMessage
	if err := json.Unmarshal(document["mcpServers"], &servers); err != nil {
		return nil, err
	}
	changed := false
	for name, server := range servers {
		updated, err := transformServerOAuthSecret(name, server, transform)
		if err != nil {
			return nil, err
		}
		changed = changed || updated
	}
	if !changed {
		return raw, nil
	}
	document["mcpServers"], _ = json.Marshal(servers)
	return json.Marshal(document)
}
func oauthObject(server map[string]json.RawMessage) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	if server["auth"] == nil {
		return nil, nil, nil
	}
	var auth map[string]json.RawMessage
	if err := json.Unmarshal(server["auth"], &auth); err != nil {
		return nil, nil, err
	}
	if auth["oauth"] == nil {
		return auth, nil, nil
	}
	var oauth map[string]json.RawMessage
	if err := json.Unmarshal(auth["oauth"], &oauth); err != nil {
		return nil, nil, err
	}
	return auth, oauth, nil
}
func transformServerOAuthSecret(name string, server map[string]json.RawMessage, transform func(string, string) (string, error)) (bool, error) {
	auth, oauth, err := oauthObject(server)
	if err != nil {
		return false, err
	}
	if oauth == nil {
		return false, nil
	}
	var secret string
	if oauth["clientSecret"] != nil {
		if err := json.Unmarshal(oauth["clientSecret"], &secret); err != nil {
			return false, err
		}
	}
	if secret == "" {
		return false, nil
	}
	next, err := transform(name, secret)
	if err != nil {
		return false, err
	}
	if next == secret {
		return false, nil
	}
	if next == "" {
		delete(oauth, "clientSecret")
		oauth["clientSecretConfigured"] = json.RawMessage("true")
	} else {
		oauth["clientSecret"], _ = json.Marshal(next)
	}
	auth["oauth"], _ = json.Marshal(oauth)
	server["auth"], _ = json.Marshal(auth)
	return true, nil
}

// IsLegacyOAuthReference 识别原有个人参数引用；它不是保存在定义中的密钥明文。
func IsLegacyOAuthReference(value string) bool {
	return strings.HasPrefix(value, "{{artifact.") && strings.HasSuffix(value, "}}")
}

// RedactOAuthSecrets 返回公共投影：应用密钥不回显，legacy 参数引用继续保持可配置。
func RedactOAuthSecrets(raw json.RawMessage) json.RawMessage {
	out, err := TransformOAuthSecrets(raw, func(_ string, value string) (string, error) {
		if IsLegacyOAuthReference(value) {
			return value, nil
		}
		return "", nil
	})
	if err != nil {
		return nil
	}
	return out
}
