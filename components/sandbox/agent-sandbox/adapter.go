// Package agentsandbox provisions Fusion task runners through the Kubernetes
// Agent Sandbox CRD. It deliberately uses the CRD's unstructured REST surface
// so the control plane does not take a controller-runtime dependency.
package agentsandbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kuberest"
	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	defaultRunnerPort                 = 8081
	defaultRunnerWebPort              = 8082
	defaultPersistentWorkspaceStorage = kuberest.DefaultPersistentWorkspaceStorage
	managedByLabel                    = kuberest.ManagedByLabel
	taskIDLabel                       = kuberest.TaskIDLabel
	installationIDLabel               = kuberest.InstallationIDLabel
	publicTaskIDKey                   = "fusion.io/task-id"
	workspaceIDKey                    = "fusion.io/workspace-id"
	terminalAtKey                     = "fusion.io/terminal-at"
	retainUntilKey                    = "fusion.io/retain-until"
	runtimeImageFenceKey              = "fusion.io/runtime-image-fence"
	runtimeUpgradeReadbackTimeout     = 10 * time.Second
	runtimeRetirementPollInterval     = 50 * time.Millisecond
)

// Config contains the narrow Kubernetes API access needed for Agent Sandbox
// resources. RuntimeClassName defaults to gvisor to make isolation explicit;
// the explicit value "default" omits runtimeClassName for local clusters whose
// node-default CRI handler is the intended runtime.
type Config struct {
	WorkspaceSourceCSIDrivers        []string
	WorkspaceSourceLocalProvisioners []string
	WorkspaceSourceLocalStorageRoot  string
	WorkspaceSourceRunnerImages      []string
	APIURL                           string
	Namespace                        string
	InstallationID                   string
	// ProviderInstanceID 是目录中的集群 ID。空值保持旧行为，沿用 InstallationID。
	ProviderInstanceID string
	DefaultImage       string
	ServiceAccount     string
	RunnerPort         int
	RunnerWebPort      int
	RuntimeClassName   string
	// DevelopmentTelemetryEnv 仅投影标准 OTLP 配置到个人环境，禁止任意凭据透传。
	DevelopmentTelemetryEnv   []sandbox.EnvVar
	DevelopmentDaemonTokenKey []byte
	BearerToken               string
	HTTPClient                *http.Client
	SecretLeases              sandbox.SecretLeaseBroker
	AdvertisedNodeHost        string
	// PersistentWorkspaceStorageClassName optionally selects the StorageClass
	// for user-owned development workspace PVCs. An empty value leaves class
	// selection to the cluster default.
	PersistentWorkspaceStorageClassName string
	// SupportsMemoryCheckpoint enables memory checkpoint/restore hibernation
	// when backed by a C/R-capable runtime controller. Defaults to false.
	SupportsMemoryCheckpoint bool
	// CheckpointExpectedMetadata optionally specifies the target runtime/node
	// fence metadata used to verify checkpoint compatibility on Wake.
	CheckpointExpectedMetadata *sandbox.CheckpointMetadata
}

// Adapter creates a Sandbox CR and its task-private Secret. The Agent Sandbox
// controller owns the singleton backing Pod; Fusion resolves the live Pod IP
// instead of creating one Kubernetes Service per dynamic Sandbox.
type Adapter struct {
	workspaceSourceRunnerImages         []string
	workspaceSourceCSIDrivers           []string
	workspaceSourceLocalProvisioners    []string
	workspaceSourceLocalStorageRoot     string
	apiURL                              *url.URL
	namespace                           string
	installationID                      string
	providerInstanceID                  string
	defaultImage                        string
	serviceAccount                      string
	runnerPort                          int
	runnerWebPort                       int
	runtimeClassName                    string
	developmentTelemetryEnv             []sandbox.EnvVar
	developmentDaemonTokenKey           []byte
	bearerToken                         string
	httpClient                          *http.Client
	secretLeases                        sandbox.SecretLeaseBroker
	advertisedNodeHost                  string
	persistentWorkspaceStorageClassName string
	supportsMemoryCheckpoint            bool
	checkpointExpectedMetadata          *sandbox.CheckpointMetadata
	publishedSourcesMu                  sync.Mutex
	publishedSources                    map[string]struct{}
}

var _ sandbox.Provider = (*Adapter)(nil)
var _ sandbox.LifecycleProvider = (*Adapter)(nil)
var _ sandbox.CreationRuntimeRetirer = (*Adapter)(nil)
var _ sandbox.SecretSealer = (*Adapter)(nil)
var _ sandbox.RetentionMarker = (*Adapter)(nil)
var _ sandbox.PersistentWorkspaceProvider = (*Adapter)(nil)
var _ sandbox.DevelopmentRuntimeUpgrader = (*Adapter)(nil)

// New validates configuration without contacting the Kubernetes API.
func New(config Config) (*Adapter, error) {
	apiURL, err := url.Parse(strings.TrimSpace(config.APIURL))
	if err != nil || apiURL.Scheme == "" || apiURL.Host == "" || (apiURL.Scheme != "http" && apiURL.Scheme != "https") {
		return nil, errors.New("Kubernetes API URL must be an absolute HTTP(S) URL")
	}
	namespace := strings.TrimSpace(config.Namespace)
	if !validDNSLabel(namespace) {
		return nil, errors.New("Kubernetes namespace must be a DNS label")
	}
	installationID := strings.TrimSpace(config.InstallationID)
	if !validDNSLabel(installationID) {
		return nil, errors.New("Agent Sandbox installation ID must be a DNS label")
	}
	providerInstanceID := strings.TrimSpace(config.ProviderInstanceID)
	if providerInstanceID == "" {
		providerInstanceID = installationID
	} else if !validDNSLabel(providerInstanceID) {
		return nil, errors.New("Agent Sandbox provider instance ID must be a DNS label")
	}
	image := strings.TrimSpace(config.DefaultImage)
	if image == "" {
		return nil, errors.New("Agent Sandbox runner default image is required")
	}
	port := config.RunnerPort
	if port == 0 {
		port = defaultRunnerPort
	}
	if port < 1 || port > 65535 {
		return nil, errors.New("Agent Sandbox runner port must be between 1 and 65535")
	}
	webPort := config.RunnerWebPort
	if webPort == 0 {
		webPort = defaultRunnerWebPort
	}
	if webPort < 1 || webPort > 65535 || webPort == port {
		return nil, errors.New("Agent Sandbox runner web port must be valid and differ from the control port")
	}
	runtimeClass := strings.TrimSpace(config.RuntimeClassName)
	if runtimeClass == "" {
		runtimeClass = "gvisor"
	} else if runtimeClass == "default" {
		// "default" is an explicit local-development opt-in to the node's
		// default CRI handler. An empty Config still fails safe to gVisor.
		runtimeClass = ""
	}
	if runtimeClass != "" && !validDNSLabel(runtimeClass) {
		return nil, errors.New("Agent Sandbox runtime class must be a DNS label")
	}
	if err := validateDevelopmentTelemetry(config.DevelopmentTelemetryEnv); err != nil {
		return nil, err
	}
	if len(config.DevelopmentDaemonTokenKey) > 0 && len(config.DevelopmentDaemonTokenKey) < 32 {
		return nil, errors.New("development daemon token key must be at least 32 bytes")
	}
	client := safehttp.CloneWithTimeout(config.HTTPClient, safehttp.DefaultTimeout, false)
	serviceAccount := strings.TrimSpace(config.ServiceAccount)
	if serviceAccount == "" {
		serviceAccount = "fusion-runner"
	}
	var expectedMeta *sandbox.CheckpointMetadata
	if config.CheckpointExpectedMetadata != nil {
		copyMeta := *config.CheckpointExpectedMetadata
		expectedMeta = &copyMeta
	}
	return &Adapter{workspaceSourceLocalProvisioners: append([]string(nil), config.WorkspaceSourceLocalProvisioners...), workspaceSourceLocalStorageRoot: config.WorkspaceSourceLocalStorageRoot, workspaceSourceRunnerImages: append([]string(nil), config.WorkspaceSourceRunnerImages...), workspaceSourceCSIDrivers: append([]string(nil), config.WorkspaceSourceCSIDrivers...), apiURL: apiURL, namespace: namespace, installationID: installationID, providerInstanceID: providerInstanceID, defaultImage: image, serviceAccount: serviceAccount, runnerPort: port, runnerWebPort: webPort, runtimeClassName: runtimeClass, developmentTelemetryEnv: append([]sandbox.EnvVar(nil), config.DevelopmentTelemetryEnv...), developmentDaemonTokenKey: append([]byte(nil), config.DevelopmentDaemonTokenKey...), bearerToken: strings.TrimSpace(config.BearerToken), httpClient: client, secretLeases: config.SecretLeases, advertisedNodeHost: strings.TrimSpace(config.AdvertisedNodeHost), persistentWorkspaceStorageClassName: strings.TrimSpace(config.PersistentWorkspaceStorageClassName), supportsMemoryCheckpoint: config.SupportsMemoryCheckpoint, checkpointExpectedMetadata: expectedMeta}, nil
}

// Create fences network access, creates the Sandbox CR, then persists its task
// Secret before committing one-time leases. A Pod can wait for a missing Secret
// without ever receiving plaintext from an uncommitted exchange.
func (a *Adapter) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	if err := ctx.Err(); err != nil {
		return sandbox.Handle{}, err
	}
	if spec.InstallationID != sandbox.InstallationID(a.installationID) {
		return sandbox.Handle{}, errors.New("SandboxSpec belongs to another installation")
	}
	if spec.Bootstrap.Readiness.Port != int32(a.runnerPort) {
		return sandbox.Handle{}, fmt.Errorf("SandboxSpec readiness port %d does not match configured runner port %d", spec.Bootstrap.Readiness.Port, a.runnerPort)
	}
	task, err := kubeworkload.TranslateTopology(spec)
	if err != nil {
		return sandbox.Handle{}, err
	}
	digest, err := spec.SpecDigest()
	if err != nil {
		return sandbox.Handle{}, err
	}
	identity, err := kubeworkload.TaskIdentity(task.ID)
	if err != nil {
		return sandbox.Handle{}, err
	}
	name := "fusion-task-" + identity
	if err := a.reserveWorkspaceSource(ctx, spec, &task, name, string(digest)); err != nil {
		return sandbox.Handle{}, err
	}
	if err := a.fenceCreationResources(ctx, name, task.ID, string(digest)); err != nil {
		return sandbox.Handle{}, err
	}
	if err := a.ensureNetworkPolicy(ctx, name, task, string(digest)); err != nil {
		return sandbox.Handle{}, err
	}
	secretErr := a.verifyExisting(ctx, a.coreResourcePath("secrets", name), string(digest))
	secretExists := secretErr == nil
	if secretErr != nil && !isNotFound(secretErr) {
		return sandbox.Handle{}, secretErr
	}
	if handle, existingErr := a.existingCreate(ctx, name, task.ID, string(digest)); existingErr == nil {
		if secretExists || a.sandboxReady(ctx, name) {
			if err := a.ensureAccessService(ctx, name, task, string(digest)); err != nil {
				return sandbox.Handle{}, err
			}
			if len(task.AccessPorts) > 0 {
				handle.Properties["accessService"] = "true"
			}
			if err := a.bindWorkspaceSource(ctx, task, handle); err != nil {
				return sandbox.Handle{}, err
			}
			return handle, nil
		}
	} else if !isNotFound(existingErr) {
		return sandbox.Handle{}, existingErr
	}
	if secretExists {
		kubeworkload.MarkPersistedSecretBindings(spec, &task)
	}
	var prepared sandbox.SecretLeasePreparation
	if !secretExists {
		prepared, err = kubeworkload.PrepareSpecSecrets(ctx, spec, a.secretLeases, &task)
		if err != nil {
			if !errors.Is(err, sandbox.ErrSecretLeaseConsumed) || a.verifyExisting(ctx, a.coreResourcePath("secrets", name), string(digest)) != nil {
				return sandbox.Handle{}, err
			}
		}
	}
	handle, createErr := a.createTask(ctx, task, string(digest))
	if prepared.ID != "" && (createErr == nil || a.verifyExisting(ctx, a.coreResourcePath("secrets", name), string(digest)) == nil) {
		commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		commitErr := a.secretLeases.CommitBatch(commitCtx, prepared.ID)
		cancel()
		if commitErr != nil {
			kubeworkload.AbortLeaseBatch(ctx, a.secretLeases, prepared.ID)
			return sandbox.Handle{}, fmt.Errorf("commit task Secret leases: %w", commitErr)
		}
	} else if prepared.ID != "" {
		kubeworkload.AbortLeaseBatch(ctx, a.secretLeases, prepared.ID)
	}
	if createErr == nil {
		createErr = a.bindWorkspaceSource(ctx, task, handle)
	}
	return handle, createErr
}

func (a *Adapter) sandboxReady(ctx context.Context, name string) bool {
	var resource sandboxRead
	return a.get(ctx, a.sandboxResourcePath(name), &resource) == nil && ready(resource.Status.Conditions)
}

func (a *Adapter) createTask(ctx context.Context, task kubeworkload.PodTask, specDigest string) (sandbox.Handle, error) {
	identity, err := kubeworkload.TaskIdentity(task.ID)
	if err != nil {
		return sandbox.Handle{}, err
	}
	name := "fusion-task-" + identity
	labels := kubeworkload.TaskLabels(task.Labels, identity, a.installationID)
	annotations := make(map[string]string, len(task.Annotations)+1)
	for key, value := range task.Annotations {
		annotations[key] = value
	}
	annotations[kubeworkload.SpecDigestKey] = specDigest
	task.Annotations = annotations
	handle := withSpecDigest(a.handle(name, task.ID, "", ""), specDigest)
	if len(task.AccessPorts) > 0 {
		handle.Properties["accessService"] = "true"
	}
	if err := a.ensureAccessService(ctx, name, task, specDigest); err != nil {
		return sandbox.Handle{}, err
	}
	if err := a.post(ctx, a.sandboxResourcePath(), a.sandboxObject(name, labels, task)); err != nil {
		if isConflict(err) {
			handle, err = a.existingCreate(ctx, name, task.ID, specDigest)
			if err != nil {
				return sandbox.Handle{}, err
			}
		} else {
			return sandbox.Handle{}, fmt.Errorf("create Agent Sandbox: %w", err)
		}
	}
	secretObject := kubeworkload.SecretObject(name, labels, task.SecretData)
	secretObject["metadata"].(map[string]any)["annotations"] = annotations
	if err := a.post(ctx, a.coreResourcePath("secrets"), secretObject); err != nil {
		if isConflict(err) {
			if err := a.verifyExisting(ctx, a.coreResourcePath("secrets", name), specDigest); err != nil {
				return sandbox.Handle{}, err
			}
		} else {
			return sandbox.Handle{}, fmt.Errorf("create task Secret: %w", err)
		}
	}
	return handle, nil
}

func (a *Adapter) ensureAccessService(ctx context.Context, name string, task kubeworkload.PodTask, specDigest string) error {
	if len(task.AccessPorts) == 0 {
		return nil
	}
	identity, err := kubeworkload.TaskIdentity(task.ID)
	if err != nil {
		return err
	}
	labels := kubeworkload.TaskLabels(task.Labels, identity, a.installationID)
	service := kuberest.AccessServiceObject(name, labels, task.AccessPorts)
	service["metadata"].(map[string]any)["annotations"] = map[string]string{kubeworkload.SpecDigestKey: specDigest}
	if err := a.post(ctx, a.coreResourcePath("services"), service); err != nil && (!isConflict(err) || a.verifyExisting(ctx, a.coreResourcePath("services", name), specDigest) != nil) {
		return fmt.Errorf("create Sandbox access Service: %w", err)
	}
	return nil
}

func (a *Adapter) verifyExisting(ctx context.Context, resourcePath, specDigest string) error {
	var resource sandboxRead
	if err := a.get(ctx, resourcePath, &resource); err != nil {
		return fmt.Errorf("resolve idempotent Agent Sandbox: %w", err)
	}
	if resource.Metadata.Labels[installationIDLabel] != a.installationID || resource.Metadata.Annotations[kubeworkload.SpecDigestKey] != specDigest {
		return errors.New("sandbox ID already exists with a different spec")
	}
	return nil
}

func (a *Adapter) existingCreate(ctx context.Context, name, taskID, specDigest string) (sandbox.Handle, error) {
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(name), &resource); err != nil {
		return sandbox.Handle{}, fmt.Errorf("resolve idempotent Agent Sandbox: %w", err)
	}
	if resource.Metadata.Labels[installationIDLabel] != a.installationID || resource.Metadata.Annotations[kubeworkload.SpecDigestKey] != specDigest {
		return sandbox.Handle{}, errors.New("sandbox ID already exists with a different spec")
	}
	return withSpecDigest(a.handle(name, taskID, resource.Metadata.Annotations[publicTaskIDKey], resource.Metadata.Annotations[workspaceIDKey]), specDigest), nil
}

func (a *Adapter) sandboxObject(name string, labels map[string]string, task kubeworkload.PodTask) map[string]any {
	template := kubeworkload.PodTemplate(labels, task, a.defaultImage, a.serviceAccount, a.runnerPort, a.runnerWebPort, name)
	podSpec := template["spec"].(map[string]any)
	if task.Purpose == sandbox.PurposeDevelopment {
		a.projectDevelopmentTelemetry(podSpec["containers"].([]any))
	}
	if a.runtimeClassName != "" {
		podSpec["runtimeClassName"] = a.runtimeClassName
	}
	return map[string]any{
		"apiVersion": "agents.x-k8s.io/v1beta1",
		"kind":       "Sandbox",
		"metadata":   map[string]any{"name": name, "labels": labels, "annotations": task.Annotations},
		"spec":       map[string]any{"podTemplate": template},
	}
}

func withSpecDigest(handle sandbox.Handle, digest string) sandbox.Handle {
	if handle.Properties == nil {
		handle.Properties = make(map[string]string)
	}
	handle.Properties["specDigest"] = digest
	handle.SpecDigest = sandbox.SpecDigest(digest)
	return handle
}

func (a *Adapter) handle(name, taskID, publicTaskID, workspaceID string) sandbox.Handle {
	return sandbox.Handle{ID: "agentsandbox:" + a.namespace + "/" + name, TaskID: taskID, PublicTaskID: publicTaskID, WorkspaceID: workspaceID, InstallationID: sandbox.InstallationID(a.installationID), ProviderID: "agent-sandbox", ProviderInstanceID: a.providerInstanceID, ProtocolVersion: sandbox.ProviderProtocolV1, Properties: map[string]string{"namespace": a.namespace, "installation": a.installationID, "sandbox": name, "secret": name}}
}

func (a *Adapter) validateHandle(handle sandbox.Handle) error {
	// 只接受当前 Provider 签发的资源身份，禁止将其他 Provider 的 Handle
	// 通过相似的 properties 解释成 Sandbox CR；拒绝发生在 Kubernetes 请求之前。
	if handle.ProviderID != "agent-sandbox" || handle.ID != "agentsandbox:"+a.namespace+"/"+handle.Properties["sandbox"] {
		return errors.New("sandbox does not belong to this Agent Sandbox adapter")
	}
	if handle.Properties["namespace"] != a.namespace || handle.Properties["installation"] != a.installationID || !validDNSLabel(handle.Properties["sandbox"]) || !validDNSLabel(handle.Properties["secret"]) {
		return errors.New("sandbox does not belong to this Agent Sandbox adapter")
	}
	return nil
}

func (a *Adapter) coreResourcePath(parts ...string) string {
	segments := append([]string{"api", "v1", "namespaces", a.namespace}, parts...)
	return "/" + path.Join(segments...)
}

func (a *Adapter) sandboxResourcePath(parts ...string) string {
	segments := append([]string{"apis", "agents.x-k8s.io", "v1beta1", "namespaces", a.namespace, "sandboxes"}, parts...)
	return "/" + path.Join(segments...)
}

func (a *Adapter) restClient() kuberest.Client {
	return kuberest.Client{APIURL: a.apiURL, BearerToken: a.bearerToken, HTTPClient: a.httpClient}
}

func (a *Adapter) post(ctx context.Context, resourcePath string, object any) error {
	stampLifecycleObject(ctx, object)
	return a.restClient().Post(ctx, resourcePath, object)
}

func (a *Adapter) get(ctx context.Context, resourcePath string, target any) error {
	return a.restClient().Get(ctx, resourcePath, target)
}

func (a *Adapter) patch(ctx context.Context, resourcePath string, object any) error {
	if sandbox.LifecycleOperationVersion(ctx) != 0 {
		return a.fencedPatch(ctx, resourcePath, object)
	}
	return a.rawPatch(ctx, resourcePath, object)
}

func (a *Adapter) rawPatch(ctx context.Context, resourcePath string, object any) error {
	return a.restClient().RawPatch(ctx, resourcePath, object)
}

func (a *Adapter) delete(ctx context.Context, resourcePath string) error {
	if sandbox.LifecycleOperationVersion(ctx) != 0 {
		return a.fencedDelete(ctx, resourcePath)
	}
	return a.restClient().DeleteRaw(ctx, resourcePath)
}

func (a *Adapter) deleteWithPreconditions(ctx context.Context, resourcePath, uid, resourceVersion string) error {
	return a.restClient().DeleteWithPreconditions(ctx, resourcePath, uid, resourceVersion)
}

type (
	condition                 = kuberest.Condition
	objectMetadata            = kuberest.ObjectMetadata
	ownerReference            = kuberest.OwnerReference
	podList                   = kuberest.PodList
	sandboxRead               = kuberest.SandboxRead
	sandboxList               = kuberest.SandboxList
	serviceRead               = kuberest.ServiceRead
	persistentVolumeClaimRead = kuberest.PersistentVolumeClaimRead
)

func isNotFound(err error) bool         { return kuberest.IsNotFound(err) }
func isConflict(err error) bool         { return kuberest.IsConflict(err) }
func validDNSLabel(value string) bool   { return kuberest.ValidDNSLabel(value) }
func ready(c []condition) bool          { return kuberest.Ready(c) }
func firstRoutableIP(v []string) string { return kuberest.FirstRoutableIP(v) }
func withEndpoint(handle sandbox.Handle, endpoint, webEndpoint string) sandbox.Handle {
	handle.Endpoint = endpoint
	handle.RunnerAccess = kuberest.DirectRunnerAccess(endpoint, webEndpoint)
	if digest := handle.Properties["specDigest"]; digest != "" {
		handle.SpecDigest = sandbox.SpecDigest(digest)
	}
	return handle
}
