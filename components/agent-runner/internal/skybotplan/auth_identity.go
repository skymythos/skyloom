package skybotplan

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
)

type signingKey struct {
	ID       string `json:"kid"`
	Type     string `json:"kty"`
	Use      string `json:"use"`
	Modulus  string `json:"n"`
	Exponent string `json:"e"`
}

func (a *Authorization) loadSigningKey(ctx context.Context, id string) (*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	response, err := a.client.Do(req)
	if err != nil {
		return nil, errors.New("ChatGPT signing key request failed")
	}
	defer func() { _ = response.Body.Close() }()
	var keys struct {
		Keys []signingKey `json:"keys"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&keys) != nil {
		return nil, errors.New("ChatGPT signing keys are unavailable")
	}
	for _, key := range keys.Keys {
		if key.ID == id && key.Type == "RSA" && (key.Use == "" || key.Use == "sig") {
			return rsaKey(key)
		}
	}
	return nil, errors.New("ChatGPT signing key is unavailable")
}

func rsaKey(key signingKey) (*rsa.PublicKey, error) {
	n, err := base64.RawURLEncoding.DecodeString(key.Modulus)
	if err != nil || len(n) < 256 || len(n) > 1024 {
		return nil, errors.New("ChatGPT signing key is invalid")
	}
	e, err := base64.RawURLEncoding.DecodeString(key.Exponent)
	if err != nil || len(e) == 0 || len(e) > 4 {
		return nil, errors.New("ChatGPT signing key is invalid")
	}
	exponent := new(big.Int).SetBytes(e)
	if !exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64() > 2147483647 {
		return nil, errors.New("ChatGPT signing key is invalid")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent.Int64())}, nil
}

func (a *Authorization) verifyIDToken(ctx context.Context, token, clientID, nonce string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(token) > 65536 {
		return "", errors.New("ChatGPT identity token is invalid")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", errors.New("ChatGPT identity token is invalid")
	}
	var header struct {
		Alg   string `json:"alg"`
		KeyID string `json:"kid"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Alg != "RS256" || header.KeyID == "" {
		return "", errors.New("ChatGPT identity token algorithm is invalid")
	}
	key, err := a.loadSigningKey(ctx, header.KeyID)
	if err != nil {
		return "", err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return "", errors.New("ChatGPT identity signature is invalid")
	}
	return validateIdentity(parts[1], clientID, nonce)
}

func validateIdentity(part, clientID, nonce string) (string, error) {
	payload, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return "", errors.New("ChatGPT identity token is invalid")
	}
	var identity struct {
		Issuer          string          `json:"iss"`
		Subject         string          `json:"sub"`
		Audience        json.RawMessage `json:"aud"`
		AuthorizedParty string          `json:"azp"`
		Nonce           string          `json:"nonce"`
		ExpiresAt       int64           `json:"exp"`
	}
	if json.Unmarshal(payload, &identity) != nil || identity.Issuer != issuer || identity.Subject == "" || identity.Nonce != nonce || identity.ExpiresAt <= time.Now().Unix() || !validAudience(identity.Audience, clientID, identity.AuthorizedParty) {
		return "", errors.New("ChatGPT identity claims are invalid")
	}
	return identity.Subject, nil
}

func validAudience(raw json.RawMessage, clientID, authorizedParty string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == clientID
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil || len(list) == 0 || (len(list) > 1 && authorizedParty != clientID) {
		return false
	}
	return slices.Contains(list, clientID)
}
