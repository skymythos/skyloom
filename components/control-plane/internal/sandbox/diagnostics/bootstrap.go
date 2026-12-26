package diagnostics

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

const maxBootstrapBytes = 128 << 10

func (s *Service) bootstrap(ctx context.Context, endpoint *url.URL, ip net.IP, identity sandboxidentity.Identity, bearerToken string) error {
	_, key, err := s.Provision(identity)
	if err != nil {
		return err
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext}
	defer transport.CloseIdleConnections()
	client := safehttp.NewWithTransport(transport, 15*time.Second, true)
	csr, err := fetchCSR(ctx, client, endpoint.String(), key, identity, bearerToken)
	if err != nil {
		return err
	}
	certificate, err := s.authority.IssueCSR(csr, identity, []net.IP{ip}, certificateTTL, time.Now())
	if err != nil {
		return fmt.Errorf("issue sandbox diagnostic certificate: %w", err)
	}
	return installCertificate(ctx, client, endpoint.String(), certificate, bearerToken)
}

func fetchCSR(ctx context.Context, client *http.Client, endpoint string, key []byte, identity sandboxidentity.Identity, bearerToken string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("invalid diagnostic bootstrap URL")
	}
	request.Header.Set("Accept", "application/json")
	if bearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch diagnostic CSR: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("diagnostic CSR HTTP status %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBootstrapBytes+1))
	if err != nil || len(raw) > maxBootstrapBytes {
		return nil, errors.New("invalid diagnostic CSR response size")
	}
	var payload struct {
		CSRPEM string `json:"csrPEM"`
		Proof  string `json:"proof"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, errors.New("invalid diagnostic CSR response")
	}
	if !sandboxidentity.VerifyCSRProof(key, identity, []byte(payload.CSRPEM), payload.Proof) {
		return nil, errors.New("invalid diagnostic CSR proof")
	}
	return []byte(payload.CSRPEM), nil
}

func installCertificate(ctx context.Context, client *http.Client, endpoint string, certificate []byte, bearerToken string) error {
	body, _ := json.Marshal(struct {
		CertificatePEM string `json:"certificatePEM"`
	}{string(certificate)})
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid diagnostic bootstrap URL")
	}
	request.Header.Set("Content-Type", "application/json")
	if bearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("install diagnostic certificate: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("diagnostic certificate HTTP status %d", response.StatusCode)
	}
	return nil
}

func (s *Service) clientTLS(expected sandboxidentity.Identity) (*tls.Config, error) {
	identity := sandboxidentity.Identity{Kind: "control-plane", ID: "fusion", Generation: 1}
	certificate, err := s.authority.IssueCSR(s.clientCSR, identity, nil, certificateTTL, time.Now())
	if err != nil {
		return nil, fmt.Errorf("issue control-plane diagnostic certificate: %w", err)
	}
	root, _ := s.authority.PEM()
	return sandboxidentity.ClientTLS(root, certificate, s.clientKey, expected)
}
