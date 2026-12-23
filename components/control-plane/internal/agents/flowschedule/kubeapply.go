package flowschedule

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// serviceAccountPath is the projected service-account directory. Tests point it
// at a temporary directory.
var serviceAccountPath = "/var/run/secrets/kubernetes.io/serviceaccount"

// FieldManager owns every field this component sets. Server-side apply uses it
// to detect conflicts, so a manual kubectl edit of a flow schedule CronJob is
// reported rather than silently reverted on the next tick — except that the
// reconciler forces ownership back, because the flow definition is the source of
// truth. 名称沿用已退役的助手例行任务：已有对象的字段归这个管理者所有。
const FieldManager = "fusion-routines"

// Applier writes rendered objects to the cluster and removes the objects of a
// target that is no longer wanted. scheduler.go depends only on this interface,
// so its tests need no cluster.
type Applier interface {
	Apply(ctx context.Context, objects []map[string]any) error
	// ListTargetIDs returns the target ids that currently own objects in the
	// namespace, so the reconciler can garbage-collect removed targets.
	ListTargetIDs(ctx context.Context, namespace string) ([]string, error)
	// DeleteTarget removes every object of one target. It must be idempotent.
	DeleteTarget(ctx context.Context, targetID, namespace string) error
}

// KubeClient is a minimal in-cluster REST client. It exists instead of a typed
// client-go dependency because this component writes six object kinds through
// server-side apply and reads none of them back.
type KubeClient struct {
	baseURL   string
	namespace string
	token     string
	client    *http.Client
}

// NewInClusterKubeClient builds the client from the pod's projected service
// account. It fails rather than falling back to an unauthenticated client: a
// Control Plane running outside a cluster must not silently skip reconciliation.
func NewInClusterKubeClient() (*KubeClient, error) {
	host := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST"))
	port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT_HTTPS"))
	if port == "" {
		port = "443"
	}
	if host == "" {
		return nil, errors.New("KUBERNETES_SERVICE_HOST is unavailable")
	}
	token, err := os.ReadFile(serviceAccountPath + "/token")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes service-account token: %w", err)
	}
	certificate, err := os.ReadFile(serviceAccountPath + "/ca.crt")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes service-account CA: %w", err)
	}
	namespace, err := os.ReadFile(serviceAccountPath + "/namespace")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes service-account namespace: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		return nil, errors.New("kubernetes service-account CA is invalid")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	return &KubeClient{baseURL: "https://" + host + ":" + port, namespace: strings.TrimSpace(string(namespace)),
		token: strings.TrimSpace(string(token)), client: safehttp.NewWithTransport(transport, 20*time.Second, false)}, nil
}

// DefaultNamespace 返回服务账号所属的 Pod 命名空间。
func (c *KubeClient) DefaultNamespace() string { return c.namespace }

// resourcePath maps an object kind to its namespaced collection path. Only the
// six kinds this component renders are known; anything else is a programming
// error, not a runtime condition to recover from.
func resourcePath(kind, namespace string) (string, error) {
	switch kind {
	case "Secret":
		return "/api/v1/namespaces/" + namespace + "/secrets", nil
	case "ServiceAccount":
		return "/api/v1/namespaces/" + namespace + "/serviceaccounts", nil
	case "ConfigMap":
		return "/api/v1/namespaces/" + namespace + "/configmaps", nil
	case "Role":
		return "/apis/rbac.authorization.k8s.io/v1/namespaces/" + namespace + "/roles", nil
	case "RoleBinding":
		return "/apis/rbac.authorization.k8s.io/v1/namespaces/" + namespace + "/rolebindings", nil
	case "CronJob":
		return "/apis/batch/v1/namespaces/" + namespace + "/cronjobs", nil
	}
	return "", fmt.Errorf("%w: unsupported flow schedule object kind %q", ErrInvalid, kind)
}

func objectField(object map[string]any, keys ...string) string {
	var cursor any = object
	for _, key := range keys {
		current, ok := cursor.(map[string]any)
		if !ok {
			return ""
		}
		cursor = current[key]
	}
	value, _ := cursor.(string)
	return value
}

// Apply server-side applies each object in order. force=true is deliberate: the
// flow definition is the desired state, so a field another manager claimed is
// taken back rather than leaving the cluster permanently out of step with it.
func (c *KubeClient) Apply(ctx context.Context, objects []map[string]any) error {
	for _, object := range objects {
		kind := objectField(object, "kind")
		name := objectField(object, "metadata", "name")
		namespace := objectField(object, "metadata", "namespace")
		if name == "" || namespace == "" {
			return fmt.Errorf("%w: flow schedule object without a name", ErrInvalid)
		}
		collection, err := resourcePath(kind, namespace)
		if err != nil {
			return err
		}
		body, err := json.Marshal(object)
		if err != nil {
			return err
		}
		query := url.Values{"fieldManager": {FieldManager}, "force": {"true"}}
		if err = c.do(ctx, http.MethodPatch, collection+"/"+name+"?"+query.Encode(), "application/apply-patch+yaml", body, nil); err != nil {
			return fmt.Errorf("apply flow schedule %s/%s: %w", kind, name, err)
		}
	}
	return nil
}

// targetKinds is the delete order: the CronJob first, so no new Job can start
// against objects that are about to disappear.
var targetKinds = []string{"CronJob", "ConfigMap", "RoleBinding", "Role", "ServiceAccount", "Secret"}

// DeleteTarget removes every object of one target by label. Selecting by label
// also removes the objects of a retired assistant routine, whose names carried a
// generation the reconciler no longer knows.
func (c *KubeClient) DeleteTarget(ctx context.Context, targetID, namespace string) error {
	selector := url.Values{"labelSelector": {LabelTarget + "=" + targetID}}.Encode()
	for _, kind := range targetKinds {
		collection, err := resourcePath(kind, namespace)
		if err != nil {
			return err
		}
		if err = c.do(ctx, http.MethodDelete, collection+"?"+selector, "", nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("delete flow schedule %s objects of %s: %w", kind, targetID, err)
		}
	}
	return nil
}

// ListTargetIDs reads the CronJobs only. Every target has one, so it is a
// complete index of what the cluster believes exists, and the other five kinds
// are named after it.
func (c *KubeClient) ListTargetIDs(ctx context.Context, namespace string) ([]string, error) {
	collection, err := resourcePath("CronJob", namespace)
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		} `json:"items"`
	}
	query := url.Values{"labelSelector": {LabelName + "=" + ProducerName}}.Encode()
	if err = c.do(ctx, http.MethodGet, collection+"?"+query, "", nil, &list); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, item := range list.Items {
		id := item.Metadata.Labels[LabelTarget]
		// A hand-rendered producer from the Python script carries no target
		// label. Ignoring it keeps the two tools from deleting each other's work.
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

func (c *KubeClient) do(ctx context.Context, method, path, contentType string, body []byte, target any) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Accept", "application/json")
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("kubernetes HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(detail)))
	}
	if target == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(target)
}
