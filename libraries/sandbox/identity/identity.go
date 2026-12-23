// Package sandboxidentity 提供内部工作负载证书签发及双向 TLS 身份校验。
package sandboxidentity

import (
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Identity 标识一个具体代际的工作负载；Generation 必须大于零。
// ID 使用原始业务标识，URI 编码由本包负责，避免分隔符造成身份歧义。
type Identity struct {
	Kind       string
	ID         string
	Generation uint64
}

// Validate 校验工作负载种类、非空且不含空白/控制字符的 UTF-8 ID 与代际。
// 例如 task/job-1/2 合法，未知 kind 或 Generation=0 返回错误。
func (i Identity) Validate() error {
	switch i.Kind {
	case "control-plane", "development", "task", "automation":
	default:
		return fmt.Errorf("unsupported workload kind %q", i.Kind)
	}
	if i.ID == "" || len(i.ID) > 256 || !utf8.ValidString(i.ID) {
		return errors.New("workload ID must contain 1..256 valid UTF-8 bytes")
	}
	if strings.ContainsFunc(i.ID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("workload ID must not contain whitespace or control characters")
	}
	if i.Generation == 0 {
		return errors.New("workload generation must be positive")
	}
	return nil
}

// URI 返回规范 SPIFFE URI，不访问网络或修改身份。
// 例如 task/job-1/2 → spiffe://fusion.internal/workload/task/am9iLTE/2。
func (i Identity) URI() (*url.URL, error) {
	if err := i.Validate(); err != nil {
		return nil, err
	}
	return &url.URL{
		Scheme: "spiffe", Host: "fusion.internal",
		Path: "/workload/" + i.Kind + "/" + base64.RawURLEncoding.EncodeToString([]byte(i.ID)) + "/" + strconv.FormatUint(i.Generation, 10),
	}, nil
}

// ParseIdentityURI 只接受本包生成的规范身份 URI；拒绝 query、fragment、转义别名及非规范代际。
func ParseIdentityURI(uri *url.URL) (Identity, error) {
	if uri == nil {
		return Identity{}, errors.New("missing workload URI")
	}
	parts := strings.Split(uri.Path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "workload" {
		return Identity{}, errors.New("invalid workload URI path")
	}
	id, err := base64.RawURLEncoding.Strict().DecodeString(parts[3])
	if err != nil {
		return Identity{}, fmt.Errorf("decode workload ID: %w", err)
	}
	generation, err := strconv.ParseUint(parts[4], 10, 64)
	if err != nil {
		return Identity{}, fmt.Errorf("decode workload generation: %w", err)
	}
	identity := Identity{Kind: parts[2], ID: string(id), Generation: generation}
	canonical, err := identity.URI()
	if err != nil {
		return Identity{}, err
	}
	if *uri != *canonical {
		return Identity{}, errors.New("workload URI is not canonical")
	}
	return identity, nil
}

// CertificateIdentity 提取证书中唯一的工作负载身份；不负责信任链或有效期校验。
// 无 URI 或多个 URI 均返回错误，调用方不能选择其中一个作为可信身份。
func CertificateIdentity(cert *x509.Certificate) (Identity, error) {
	if cert == nil || len(cert.URIs) != 1 {
		return Identity{}, errors.New("certificate must contain exactly one workload URI")
	}
	return ParseIdentityURI(cert.URIs[0])
}
