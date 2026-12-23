package sandboxidentity

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"
)

// MaxCertificateLifetime 限制叶证书最长有效期，缩小失窃凭据的使用窗口。
const MaxCertificateLifetime = 24 * time.Hour

// Authority 持有内部自签根 CA 及私钥；构造后不可变，可并发签发。
// 证书持久化、密钥访问控制与 CA 轮换由调用方负责。
type Authority struct {
	certificate *x509.Certificate
	key         crypto.Signer
	certPEM     []byte
	keyPEM      []byte
}

// NewAuthority 创建以 now 为起点、lifetime 为有效期的 Ed25519 根 CA。
// lifetime 至少一秒；例如 365*24h → 一年 CA，非正有效期返回错误。
func NewAuthority(now time.Time, lifetime time.Duration) (*Authority, error) {
	if lifetime < time.Second {
		return nil, errors.New("authority lifetime must be at least one second")
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate authority key: %w", err)
	}
	serial, err := newSerial()
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Fusion internal workload CA"},
		NotBefore: now.UTC().Truncate(time.Second), NotAfter: now.Add(lifetime).UTC().Truncate(time.Second),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, privateKey)
	if err != nil {
		return nil, fmt.Errorf("create authority certificate: %w", err)
	}
	keyPEM, err := encodeKey(privateKey)
	if err != nil {
		return nil, err
	}
	return ParseAuthority(encodeCertificate(der), keyPEM)
}

// ParseAuthority 载入一个自签根 CA 与匹配的 PKCS#8 私钥，拒绝多余 PEM 数据。
// 不以当前时钟拒绝过期 CA；签发时使用显式 now 检查其有效期。
func ParseAuthority(certPEM, keyPEM []byte) (*Authority, error) {
	cert, err := parseRoot(certPEM)
	if err != nil {
		return nil, err
	}
	if _, err := decodePEM(keyPEM, "PRIVATE KEY"); err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load authority key pair: %w", err)
	}
	key, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, errors.New("authority key cannot sign certificates")
	}
	return &Authority{certificate: cert, key: key, certPEM: append([]byte(nil), certPEM...), keyPEM: append([]byte(nil), keyPEM...)}, nil
}

// PEM 返回 CA 证书和私钥的独立副本，调用方修改结果不会改变签发状态。
func (a *Authority) PEM() (cert, key []byte) {
	return append([]byte(nil), a.certPEM...), append([]byte(nil), a.keyPEM...)
}

func parseRoot(data []byte) (*x509.Certificate, error) {
	der, err := decodePEM(data, "CERTIFICATE")
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse root certificate: %w", err)
	}
	if !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, errors.New("root certificate is not a signing CA")
	}
	if err := cert.CheckSignatureFrom(cert); err != nil {
		return nil, fmt.Errorf("verify self-signed root: %w", err)
	}
	return cert, nil
}

func newSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 159)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	return serial.Add(serial, big.NewInt(1)), nil
}

func encodeKey(key crypto.Signer) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("marshal private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func encodeCertificate(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func decodePEM(data []byte, kind string) ([]byte, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != kind || len(block.Headers) != 0 || len(rest) != 0 {
		return nil, fmt.Errorf("expected exactly one %s PEM block", kind)
	}
	if !bytes.HasPrefix(data, []byte("-----BEGIN ")) {
		return nil, errors.New("unexpected data before PEM block")
	}
	return block.Bytes, nil
}
