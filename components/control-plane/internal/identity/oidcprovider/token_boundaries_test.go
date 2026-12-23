package oidcprovider

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	coreoidc "github.com/coreos/go-oidc/v3/oidc"
)

func TestProtocolRejectsExpiredCodeAndInvalidClientSecret(t *testing.T) {
	f := newFixture(t)
	f.login(t)
	code := f.code(t)
	if _, err := f.pool.Exec(t.Context(), `UPDATE oidc_provider_requests SET expires_at=now()-interval '1 second' WHERE issuer=$1`, f.config.Issuer); err != nil {
		t.Fatal(err)
	}
	if response, _ := f.exchange(t, code, strings.Repeat("v", 43)); response.StatusCode == 200 {
		t.Fatal("expired code exchanged")
	}
	code = f.code(t)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {f.config.Clients[0].Redirects[0]}, "code_verifier": {strings.Repeat("v", 43)}}
	request, _ := http.NewRequest(http.MethodPost, f.config.Issuer+"/oauth/token", strings.NewReader(form.Encode()))
	request.SetBasicAuth("maas", "wrong-secret")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := f.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode == 200 {
		t.Fatal("wrong client secret accepted")
	}
	f.authorization(t, nil)
	var expired int
	if err = f.pool.QueryRow(t.Context(), `SELECT count(*) FROM oidc_provider_requests WHERE issuer=$1 AND expires_at<now()`, f.config.Issuer).Scan(&expired); err != nil {
		t.Fatal(err)
	}
	if expired != 0 {
		t.Fatal("expired transactions accumulated")
	}
}

func TestIDTokenAudienceAndStoredKeyIntegrity(t *testing.T) {
	f := newFixture(t)
	f.login(t)
	_, tokens := f.exchange(t, f.code(t), strings.Repeat("v", 43))
	ctx := coreoidc.ClientContext(t.Context(), f.client)
	provider, err := coreoidc.NewProvider(ctx, f.config.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = provider.Verifier(&coreoidc.Config{ClientID: "different-client"}).Verify(ctx, tokens["id_token"].(string)); err == nil {
		t.Fatal("wrong token audience accepted")
	}
	var encrypted []byte
	if err = f.pool.QueryRow(t.Context(), `SELECT encrypted_key FROM oidc_provider_keys WHERE issuer=$1`, f.config.Issuer).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encrypted), "RSA PRIVATE KEY") || len(encrypted) == 0 {
		t.Fatal("signer persisted without encryption")
	}
	encrypted[0] ^= 1
	if _, err = decodeKey(encrypted, f.key, f.config.Issuer); err == nil {
		t.Fatal("tampered signer accepted")
	}
}
