package agentsandbox

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

var serviceAccountDirectory = "/var/run/secrets/kubernetes.io/serviceaccount"

// InClusterConfig builds the Kubernetes REST configuration for an Agent
// Sandbox Adapter from the control-plane service account. Runner Pods keep
// automountServiceAccountToken disabled in their PodTemplate.
func InClusterConfig(namespace, defaultImage, runtimeClassName, installationID string) (Config, error) {
	host := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST"))
	port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT_HTTPS"))
	if port == "" {
		port = "443"
	}
	if host == "" {
		return Config{}, errors.New("KUBERNETES_SERVICE_HOST is unavailable")
	}
	token, err := os.ReadFile(serviceAccountDirectory + "/token")
	if err != nil {
		return Config{}, fmt.Errorf("read Kubernetes service-account token: %w", err)
	}
	certificate, err := os.ReadFile(serviceAccountDirectory + "/ca.crt")
	if err != nil {
		return Config{}, fmt.Errorf("read Kubernetes service-account CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		return Config{}, errors.New("Kubernetes service-account CA is invalid")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	return Config{
		APIURL:           "https://" + host + ":" + port,
		Namespace:        namespace,
		InstallationID:   installationID,
		DefaultImage:     defaultImage,
		RuntimeClassName: runtimeClassName,
		BearerToken:      strings.TrimSpace(string(token)),
		HTTPClient:       safehttp.NewWithTransport(transport, 15*time.Second, false),
	}, nil
}
