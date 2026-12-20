package gitconnector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const boundCredentialPrefix = "bound-v1."

func connectorBinding(connector Connector) string {
	value := string(connector.Provider) + "\x00" + strings.TrimRight(connector.BaseURL, "/") + "\x00" + strings.TrimRight(connector.APIBaseURL, "/")
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func bindingMatches(connector Connector, ciphertext string) bool {
	return strings.HasPrefix(ciphertext, boundCredentialPrefix+connectorBinding(connector)+".")
}

func boundAAD(aad []byte, binding string) []byte {
	return append(append(append([]byte{}, aad...), 0), []byte(binding)...)
}

func (r *Registry) encryptBound(ctx context.Context, connector Connector, secret string, aad []byte) (string, string, error) {
	binding := connectorBinding(connector)
	aad = boundAAD(aad, binding)
	dek := make([]byte, 32)
	defer clear(dek)
	if _, err := rand.Read(dek); err != nil {
		return "", "", err
	}
	ciphertext, err := seal(dek, []byte(secret), aad)
	if err != nil {
		return "", "", err
	}
	wrapped, err := r.keys.Wrap(ctx, dek, aad)
	return boundCredentialPrefix + binding + "." + ciphertext, wrapped, err
}

func (r *Registry) decryptBound(ctx context.Context, connector Connector, ciphertext, wrapped, keyVersion string, aad []byte) (string, error) {
	if !bindingMatches(connector, ciphertext) {
		return "", ErrSecretUnavailable
	}
	binding := connectorBinding(connector)
	aad = boundAAD(aad, binding)
	dek, err := r.keys.Unwrap(ctx, keyVersion, wrapped, aad)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	defer clear(dek)
	secret, err := open(dek, strings.TrimPrefix(ciphertext, boundCredentialPrefix+binding+"."), aad)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	defer clear(secret)
	return string(secret), nil
}
