package maasintegration

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config 将安装绑定到确定的协议及管理端点；禁用时不要求数据库或 Token，也不访问远端。
type Config struct {
	Enabled          bool
	ControlPlaneURL  string
	GatewayURL       string
	ConsoleURL       string
	Issuer           string
	IntegrationToken string
	AllowHTTP        bool
}

// ConfigFromEnv 读取部署配置；管理凭据不进入任何 HTTP 状态响应。
func ConfigFromEnv() (Config, error) {
	config := Config{ControlPlaneURL: os.Getenv("FUSION_MAAS_CONTROL_PLANE_URL"), GatewayURL: os.Getenv("FUSION_MAAS_GATEWAY_URL"), ConsoleURL: os.Getenv("FUSION_MAAS_CONSOLE_URL"), Issuer: os.Getenv("FUSION_MAAS_ISSUER")}
	var err error
	if config.Enabled, err = envBool("FUSION_MAAS_ENABLED"); err != nil {
		return Config{}, err
	}
	if !config.Enabled {
		return config, nil
	}
	if config.AllowHTTP, err = envBool("FUSION_MAAS_ALLOW_HTTP"); err != nil {
		return Config{}, err
	}
	if config.Issuer == "" {
		config.Issuer = strings.TrimRight(os.Getenv("FUSION_PUBLIC_BASE_URL"), "/") + "/oidc"
	}
	config.IntegrationToken = os.Getenv("FUSION_MAAS_INTEGRATION_TOKEN")
	if path := os.Getenv("FUSION_MAAS_INTEGRATION_TOKEN_FILE"); path != "" {
		if config.IntegrationToken != "" {
			return Config{}, fmt.Errorf("%w: token and token file both configured", ErrInvalid)
		}
		value, readErr := readTokenFile(path)
		if readErr != nil {
			return Config{}, fmt.Errorf("read MaaS integration token file: %w", readErr)
		}
		config.IntegrationToken = strings.TrimSpace(string(value))
	}
	return config, config.validate()
}

func envBool(name string) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%w: invalid %s", ErrInvalid, name)
	}
	return parsed, nil
}

func (c Config) validate() error {
	if !c.Enabled {
		return nil
	}
	if len(c.IntegrationToken) < 16 || len(c.IntegrationToken) > 16384 || strings.ContainsAny(c.IntegrationToken, "\r\n") {
		return fmt.Errorf("%w: FUSION_MAAS_INTEGRATION_TOKEN must contain 16–16384 bytes without line breaks", ErrInvalid)
	}
	fields := map[string]string{"FUSION_MAAS_CONTROL_PLANE_URL": c.ControlPlaneURL, "FUSION_MAAS_GATEWAY_URL": c.GatewayURL, "FUSION_MAAS_CONSOLE_URL": c.ConsoleURL, "FUSION_MAAS_ISSUER": c.Issuer}
	for name, value := range fields {
		if err := c.validateURL(name, value); err != nil {
			return err
		}
	}
	return nil
}

func (c Config) validateURL(name, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: %s requires an absolute URL without user info, query or fragment", ErrInvalid, name)
	}
	if parsed.Scheme != "https" && (!c.AllowHTTP || parsed.Scheme != "http") {
		return fmt.Errorf("%w: %s requires HTTPS (isolated local HTTP requires FUSION_MAAS_ALLOW_HTTP)", ErrInvalid, name)
	}
	return nil
}

func readTokenFile(path string) ([]byte, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(absolute))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(filepath.Base(absolute))
}

func (c Config) binding() string {
	digest := sha256.Sum256([]byte(c.Issuer + "\x00" + c.ControlPlaneURL + "\x00" + c.GatewayURL))
	return hex.EncodeToString(digest[:])
}
