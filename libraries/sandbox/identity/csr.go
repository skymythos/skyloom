package sandboxidentity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"
)

// NewCSR 创建 Ed25519 私钥和仅包含公钥的 CSR，均以 PEM 返回。
// 返回值用于 IssueCSR；身份与 IP 必须由可信签发方另行传入，不从申请者声明中继承。
func NewCSR() (csrPEM, keyPEM []byte, err error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate workload key: %w", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate request: %w", err)
	}
	keyPEM, err = encodeKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), keyPEM, nil
}

// IssueCSR 使用已验证签名的 Ed25519 公钥签发叶证书，不继承 CSR 的身份、SAN 或扩展。
// control-plane 只获 ClientAuth；其余种类只获 ServerAuth 且至少需要一个有效 IP。
// 例如 task/job-1/2 + 127.0.0.1 + 1h → 一小时证书；ttl 超过 24h、
// 小于一秒或越过 CA 有效期均返回错误。now 为确定有效期的签发时刻，不修改 CA。
func (a *Authority) IssueCSR(csrPEM []byte, identity Identity, ips []net.IP, ttl time.Duration, now time.Time) ([]byte, error) {
	uri, err := identity.URI()
	if err != nil {
		return nil, err
	}
	if err := a.validateLifetime(now, ttl); err != nil {
		return nil, err
	}
	publicKey, err := csrPublicKey(csrPEM)
	if err != nil {
		return nil, err
	}
	addresses, err := certificateIPs(identity.Kind, ips)
	if err != nil {
		return nil, err
	}
	serial, err := newSerial()
	if err != nil {
		return nil, err
	}
	usage := x509.ExtKeyUsageServerAuth
	if identity.Kind == "control-plane" {
		usage = x509.ExtKeyUsageClientAuth
	}
	template := &x509.Certificate{
		SerialNumber: serial, NotBefore: now.UTC().Truncate(time.Second), NotAfter: now.Add(ttl).UTC().Truncate(time.Second),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
		BasicConstraintsValid: true, URIs: []*url.URL{uri}, IPAddresses: addresses,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.certificate, publicKey, a.key)
	if err != nil {
		return nil, fmt.Errorf("sign workload certificate: %w", err)
	}
	return encodeCertificate(der), nil
}

func (a *Authority) validateLifetime(now time.Time, ttl time.Duration) error {
	if a == nil || a.certificate == nil || a.key == nil {
		return errors.New("authority is not initialized")
	}
	if ttl < time.Second || ttl > MaxCertificateLifetime {
		return errors.New("certificate lifetime must be between one second and 24 hours")
	}
	if now.Before(a.certificate.NotBefore) || !now.Before(a.certificate.NotAfter) {
		return errors.New("authority is not valid at issuance time")
	}
	if now.Add(ttl).After(a.certificate.NotAfter) {
		return errors.New("certificate lifetime exceeds authority validity")
	}
	return nil
}

func csrPublicKey(data []byte) (ed25519.PublicKey, error) {
	der, err := decodePEM(data, "CERTIFICATE REQUEST")
	if err != nil {
		return nil, err
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, fmt.Errorf("parse certificate request: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("verify certificate request signature: %w", err)
	}
	publicKey, ok := csr.PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("certificate request requires an Ed25519 public key")
	}
	return publicKey, nil
}

func certificateIPs(kind string, ips []net.IP) ([]net.IP, error) {
	if kind != "control-plane" && len(ips) == 0 {
		return nil, errors.New("server certificate requires at least one IP SAN")
	}
	result := make([]net.IP, 0, len(ips))
	for _, ip := range ips {
		parsed := ip.To16()
		if parsed == nil || parsed.IsUnspecified() || parsed.IsMulticast() {
			return nil, errors.New("certificate IP SAN must be a valid unicast address")
		}
		result = append(result, append(net.IP(nil), parsed...))
	}
	return result, nil
}
