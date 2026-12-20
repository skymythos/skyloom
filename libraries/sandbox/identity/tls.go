package sandboxidentity

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
)

// ClientTLS 构造 TLS 1.3 客户端，要求本地证书为 control-plane 身份。
// 默认验证 CA 链、有效期及目标 IP/DNS，再核对 expected 的完整工作负载身份；
// 例如 expected=task/job-1/2 会拒绝 task/job-1/1。拨号方不得覆盖 ServerName
// 为与实际目标不同的名称，也不得启用 InsecureSkipVerify。
// 轮换时可在启动连接前设置 GetClientCertificate，返回新证书并保留本配置的校验器。
func ClientTLS(rootPEM, certPEM, keyPEM []byte, expected Identity) (*tls.Config, error) {
	if err := expected.Validate(); err != nil {
		return nil, err
	}
	if expected.Kind == "control-plane" {
		return nil, errors.New("expected server identity cannot be control-plane")
	}
	roots, pair, identity, err := tlsMaterial(rootPEM, certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if identity.Kind != "control-plane" {
		return nil, errors.New("client certificate must identify control-plane")
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair},
		VerifyConnection: func(state tls.ConnectionState) error {
			identity, err := verifiedIdentity(state)
			if err != nil {
				return err
			}
			if identity != expected {
				return fmt.Errorf("server workload identity mismatch: got %+v, expected %+v", identity, expected)
			}
			return nil
		},
	}, nil
}

// ServerTLS 构造 TLS 1.3 服务端，要求本地证书为非 control-plane 工作负载。
// RequireAndVerifyClientCert 强制校验客户端证书，再拒绝任何非 control-plane 身份。
// 例如无客户端证书或客户端为 task 身份 → 握手失败。
// 轮换时在启动服务前清空 Certificates 并设置 GetCertificate，保留身份及证书链校验。
func ServerTLS(rootPEM, certPEM, keyPEM []byte) (*tls.Config, error) {
	roots, pair, identity, err := tlsMaterial(rootPEM, certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if identity.Kind == "control-plane" {
		return nil, errors.New("server certificate cannot identify control-plane")
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, ClientCAs: roots, Certificates: []tls.Certificate{pair},
		ClientAuth: tls.RequireAndVerifyClientCert,
		VerifyConnection: func(state tls.ConnectionState) error {
			identity, err := verifiedIdentity(state)
			if err != nil {
				return err
			}
			if identity.Kind != "control-plane" {
				return errors.New("client certificate must identify control-plane")
			}
			return nil
		},
	}, nil
}

func tlsMaterial(rootPEM, certPEM, keyPEM []byte) (*x509.CertPool, tls.Certificate, Identity, error) {
	root, err := parseRoot(rootPEM)
	if err != nil {
		return nil, tls.Certificate{}, Identity{}, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, tls.Certificate{}, Identity{}, fmt.Errorf("load workload key pair: %w", err)
	}
	identity, err := CertificateIdentity(pair.Leaf)
	if err != nil {
		return nil, tls.Certificate{}, Identity{}, err
	}
	if pair.Leaf.IsCA {
		return nil, tls.Certificate{}, Identity{}, errors.New("workload certificate must not be a CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	return roots, pair, identity, nil
}

func verifiedIdentity(state tls.ConnectionState) (Identity, error) {
	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return Identity{}, errors.New("peer certificate chain was not verified")
	}
	if state.PeerCertificates[0].IsCA {
		return Identity{}, errors.New("peer workload certificate must not be a CA")
	}
	return CertificateIdentity(state.PeerCertificates[0])
}
