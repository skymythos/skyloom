// Package kubeworkload lowers provider-neutral Sandbox specifications into the
// Kubernetes workload shapes shared by built-in Kubernetes-backed providers.
package kubeworkload

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	managedByLabel      = "app.kubernetes.io/managed-by"
	taskIDLabel         = "fusion.io/task-id"
	installationIDLabel = "fusion.io/installation-id"
	SpecDigestKey       = "fusion.io/spec-digest"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// PodTask is the Kubernetes-only lowering of a provider-neutral SandboxSpec.
// It never crosses the sandbox.Provider seam.
type PodTask struct {
	WorkspaceSourceDisabled         bool
	WorkspaceSource                 *source.Binding
	ID                              string
	Purpose                         sandbox.Purpose
	Image                           string
	RuntimeCommand                  []string
	RuntimeArgs                     []string
	Readiness                       sandbox.Readiness
	Network                         sandbox.NetworkIntent
	Labels                          map[string]string
	Annotations                     map[string]string
	RepositoryURL                   string
	BaseBranch                      string
	BaseRevision                    string
	GitProxyAddress                 string
	GitProxyTaskID                  string
	Env                             []sandbox.EnvVar
	SecretData                      map[string]string
	SecretEnv                       []SecretEnvVar
	InitSecretEnv                   []SecretEnvVar
	CapabilityLock                  sandbox.CapabilityLock
	CapabilityMaterializerImage     string
	CapabilityMaterializerSecretEnv []SecretEnvVar
	MCPSecretEnv                    map[string][]SecretEnvVar
	Resources                       sandbox.ResourceRequirements
	PersistentWorkspace             *sandbox.PersistentWorkspace
	PreferredNodeName               string
	InitializeRepository            bool `json:"-"`
	AccessPorts                     []sandbox.AccessPort
}

type Task = PodTask
type EnvVar = sandbox.EnvVar
type SecretEnvVar struct {
	Name      string
	SecretKey string
}
type ResourceRequirements = sandbox.ResourceRequirements
type CapabilityLock = sandbox.CapabilityLock
type SkillBundleLock = sandbox.SkillBundleLock
type LocalMCPLock = sandbox.LocalMCPLock
type RemoteMCPLock = sandbox.RemoteMCPLock
type ConnectorBindingLock = sandbox.ConnectorBindingLock
type StageCapabilityProfile = sandbox.StageCapabilityProfile

// TaskIdentity returns a stable DNS-label-safe identity for a Sandbox task.
func TaskIdentity(taskID string) (string, error) {
	trimmed := strings.TrimSpace(taskID)
	if trimmed == "" {
		return "", errors.New("task ID is required")
	}
	lower := strings.ToLower(trimmed)
	var builder strings.Builder
	for _, character := range lower {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') {
			builder.WriteRune(character)
		} else {
			builder.WriteByte('-')
		}
	}
	identity := strings.Trim(builder.String(), "-")
	if identity == "" {
		return "", errors.New("task ID does not contain a Kubernetes-safe name")
	}
	if identity != lower {
		sum := sha256.Sum256([]byte(trimmed))
		identity += "-" + hex.EncodeToString(sum[:])[:8]
	}
	if len(identity) > 47 { // "fusion-task-" plus identity must fit the 63-char DNS label limit.
		sum := sha256.Sum256([]byte(trimmed))
		identity = strings.Trim(identity[:38], "-") + "-" + hex.EncodeToString(sum[:])[:8]
	}
	if !validDNSLabel(identity) {
		return "", errors.New("task ID cannot be converted to a Kubernetes-safe name")
	}
	return identity, nil
}

func validDNSLabel(value string) bool {
	return len(value) <= 63 && dnsLabel.MatchString(value)
}

// TaskLabels returns caller labels plus Fusion ownership, installation, and
// task labels. InstallationID fences lifecycle operations when installations
// share a namespace.
func TaskLabels(custom map[string]string, taskID, installationID string) map[string]string {
	labels := make(map[string]string, len(custom)+3)
	for key, value := range custom {
		labels[key] = value
	}
	labels[managedByLabel] = "fusion"
	labels[taskIDLabel] = taskID
	labels[installationIDLabel] = installationID
	return labels
}

// PodTemplate builds the reusable PodTemplate shape for Kubernetes-backed
// sandbox controllers. The caller owns naming and wraps this into its own API
// object; secret references retain the supplied task-private Secret name.
func PodTemplate(labels map[string]string, task Task, defaultImage, serviceAccount string, controlPort, webPort int, secretName string) map[string]any {
	image := strings.TrimSpace(task.Image)
	if image == "" {
		image = defaultImage
	}
	readiness := task.Readiness
	if readiness.HTTPPath == "" {
		readiness = sandbox.Readiness{HTTPPath: "/healthz", Port: int32(controlPort), Timeout: 10 * time.Second}
	}
	readinessProbe := httpProbe(readiness.HTTPPath, controlPort, probeFailureThreshold(readiness.Timeout))
	if readiness.InitialDelay > 0 {
		readinessProbe["initialDelaySeconds"] = int((readiness.InitialDelay + time.Second - 1) / time.Second)
	}
	container := map[string]any{
		"name":           "runner",
		"image":          image,
		"command":        []string{"/app/fusion-harness", "workflow"},
		"ports":          containerPorts(task, controlPort, webPort),
		"volumeMounts":   runnerVolumeMounts(task.Purpose, task.PersistentWorkspace != nil, !task.CapabilityLock.Empty()),
		"readinessProbe": readinessProbe,
		"livenessProbe":  httpProbe(readiness.HTTPPath, controlPort, probeFailureThreshold(readiness.Timeout)),
	}
	if task.Purpose == sandbox.PurposeDevelopment || task.Purpose == sandbox.PurposeGroup {
		container["startupProbe"] = fastStartupProbe(readiness.HTTPPath, controlPort, readiness.Timeout)
	}
	if len(task.RuntimeCommand) > 0 {
		container["command"] = append([]string(nil), task.RuntimeCommand...)
	}
	if task.RuntimeArgs != nil {
		container["args"] = append([]string(nil), task.RuntimeArgs...)
	}
	if env := podEnv(task, secretName); len(env) > 0 {
		container["env"] = env
	}
	if resources := resourceObject(task.Resources); resources != nil {
		container["resources"] = resources
	}
	container["securityContext"] = containerSecurityObject()
	containers := []any{container}
	for _, capability := range task.CapabilityLock.LocalMCP {
		containers = append(containers, localMCPContainer(capability, task.MCPSecretEnv[capability.ID], secretName))
	}
	for _, capability := range task.CapabilityLock.RemoteMCP {
		containers = append(containers, remoteMCPProxyContainer(image, capability, task.MCPSecretEnv[capability.ID], secretName))
	}
	initContainers := []any{}
	if task.Purpose == sandbox.PurposeDevelopment || task.Purpose == sandbox.PurposeGroup {
		initContainers = append(initContainers, developmentHomeInitContainer(image, task.PersistentWorkspace != nil))
	}
	if task.InitializeRepository || strings.TrimSpace(task.RepositoryURL) != "" {
		initContainers = append(initContainers, repositoryCloneContainer(image, task, secretName))
	}
	if len(task.CapabilityLock.Skills) > 0 {
		initContainers = append(initContainers, capabilityMaterializerContainer(task, secretName))
	}
	spec := map[string]any{
		// The first remote runtime keeps DAG state in the Pod filesystem. A
		// runner process crash therefore terminates this Sandbox honestly; a
		// future SQLite recovery slice may switch this back to Always.
		"restartPolicy":                "Never",
		"automountServiceAccountToken": false,
		"containers":                   containers,
		"initContainers":               initContainers,
		"volumes":                      runnerVolumes(task.PersistentWorkspace, !task.CapabilityLock.Empty()),
		"securityContext":              podSecurityObject(),
	}
	if !taskRunner(task.Purpose) {
		// 开发机和 agent-run Sandbox 通过显式配置和 DNS 发现服务，不把命名空间内全部 Service 地址注入环境。
		spec["enableServiceLinks"] = false
	}
	if serviceAccount != "" {
		spec["serviceAccountName"] = serviceAccount
	}
	if affinity := preferredNodeAffinity(task.PreferredNodeName); affinity != nil {
		spec["affinity"] = affinity
	}
	addWorkspaceSource(spec, container, task, image)
	metadata := map[string]any{"labels": labels}
	if len(task.Annotations) > 0 {
		annotations := make(map[string]string, len(task.Annotations))
		for key, value := range task.Annotations {
			annotations[key] = value
		}
		metadata["annotations"] = annotations
	}
	return map[string]any{"metadata": metadata, "spec": spec}
}

func probeFailureThreshold(timeout time.Duration) int {
	threshold := int((timeout + 2*time.Second - 1) / (2 * time.Second))
	if threshold < 1 {
		return 1
	}
	return threshold
}

func fastStartupProbe(healthPath string, port int, timeout time.Duration) map[string]any {
	return map[string]any{
		"httpGet":             map[string]any{"path": healthPath, "port": port},
		"periodSeconds":       1,
		"initialDelaySeconds": 0,
		"failureThreshold":    startupProbeFailureThreshold(timeout),
	}
}

func startupProbeFailureThreshold(timeout time.Duration) int {
	threshold := int((timeout + time.Second - 1) / time.Second)
	if threshold < 1 {
		return 1
	}
	return threshold
}

func preferredNodeAffinity(nodeName string) map[string]any {
	trimmed := strings.TrimSpace(nodeName)
	if trimmed == "" {
		return nil
	}
	return map[string]any{
		"nodeAffinity": map[string]any{
			"preferredDuringSchedulingIgnoredDuringExecution": []any{
				map[string]any{
					"weight": 100,
					"preference": map[string]any{
						"matchExpressions": []any{
							map[string]any{
								"key":      "kubernetes.io/hostname",
								"operator": "In",
								"values":   []string{trimmed},
							},
						},
					},
				},
			},
		},
	}
}

// SecretObject builds the task-private Secret used by the reusable PodTemplate.
func SecretObject(name string, labels map[string]string, values map[string]string) map[string]any {
	data := make(map[string]string, len(values))
	for key, value := range values {
		data[key] = value
	}
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": name, "labels": labels},
		"type":       "Opaque",
		"stringData": data,
	}
}

// NetworkPolicyObject preserves ingress and renders the explicit direct-egress
// intent. Older allow-list specs retain their proxy routes during migration.
func NetworkPolicyObject(name string, labels map[string]string, intent sandbox.NetworkIntent, accessPorts ...sandbox.AccessPort) map[string]any {
	egress := []any{
		map[string]any{
			"to": []any{map[string]any{
				"namespaceSelector": map[string]any{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
				"podSelector":       map[string]any{"matchLabels": map[string]string{"k8s-app": "kube-dns"}},
			}},
			"ports": []any{map[string]any{"protocol": "UDP", "port": 53}, map[string]any{"protocol": "TCP", "port": 53}},
		},
		map[string]any{"to": []any{map[string]any{"podSelector": map[string]any{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-control-plane"}}}}, "ports": []any{map[string]any{"protocol": "TCP", "port": 8080}, map[string]any{"protocol": "TCP", "port": 8082}, map[string]any{"protocol": "TCP", "port": 8085}}},
		map[string]any{"to": []any{map[string]any{"podSelector": map[string]any{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-otel-collector"}}}}, "ports": []any{map[string]any{"protocol": "TCP", "port": 4318}}},
	}
	if intent.EgressPolicy == sandbox.EgressAllowAll {
		egress = []any{map[string]any{}}
	}
	ingress := gatewayIngress(labels)
	for _, access := range accessPorts {
		entry := map[string]any{"ports": []any{map[string]any{"protocol": "TCP", "port": access.Port}}}
		if access.Exposure == sandbox.AccessInternal {
			entry["from"] = []any{map[string]any{"podSelector": map[string]any{"matchLabels": map[string]string{"app.kubernetes.io/name": "fusion-control-plane"}}}}
		}
		ingress = append(ingress, entry)
	}
	return map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
		"metadata": map[string]any{"name": name, "labels": labels},
		"spec": map[string]any{
			"podSelector": map[string]any{"matchLabels": map[string]string{taskIDLabel: labels[taskIDLabel], installationIDLabel: labels[installationIDLabel]}},
			"policyTypes": []string{"Ingress", "Egress"},
			"ingress":     ingress,
			"egress":      egress,
		},
	}
}

func podEnv(task Task, secretName string) []any {
	entries := make([]any, 0, len(task.Env)+len(task.SecretEnv)+1)
	for _, env := range task.Env {
		entries = append(entries, map[string]any{"name": env.Name, "value": env.Value})
	}
	for _, env := range task.SecretEnv {
		entries = append(entries, map[string]any{"name": env.Name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": env.SecretKey}}})
	}
	if !task.CapabilityLock.Empty() {
		content, _ := sandbox.CapabilityLockJSON(task.CapabilityLock)
		entries = append(entries, map[string]any{"name": "FUSION_CAPABILITY_LOCK_JSON", "value": content})
	}
	return entries
}

func resourceObject(resources ResourceRequirements) map[string]any {
	if len(resources.Requests) == 0 && len(resources.Limits) == 0 {
		return nil
	}
	result := make(map[string]any, 2)
	if len(resources.Requests) > 0 {
		result["requests"] = sortedStringMap(resources.Requests)
	}
	if len(resources.Limits) > 0 {
		result["limits"] = sortedStringMap(resources.Limits)
	}
	return result
}

func podSecurityObject() map[string]any {
	return map[string]any{"runAsNonRoot": true, "runAsUser": int64(10001), "runAsGroup": int64(10001), "fsGroup": int64(10001), "fsGroupChangePolicy": "OnRootMismatch"}
}

func containerSecurityObject() map[string]any {
	result := map[string]any{
		"allowPrivilegeEscalation": false,
		"readOnlyRootFilesystem":   true,
		"runAsNonRoot":             true,
		"seccompProfile":           map[string]string{"type": "RuntimeDefault"},
		"capabilities":             map[string]any{"drop": []string{"ALL"}},
	}
	return result
}

func runnerVolumes(persistentWorkspace *sandbox.PersistentWorkspace, withCapabilities bool) []any {
	volumes := []any{
		map[string]any{"name": "runtime", "emptyDir": map[string]any{}},
		map[string]any{"name": "workspace", "emptyDir": map[string]any{}},
		map[string]any{"name": "tmp", "emptyDir": map[string]any{}},
		map[string]any{"name": "home", "emptyDir": map[string]any{}},
		map[string]any{"name": "agent-session", "emptyDir": map[string]any{}},
		map[string]any{"name": "agent-owner", "emptyDir": map[string]any{}},
	}
	if persistentWorkspace != nil {
		claim := map[string]any{"claimName": persistentWorkspace.Reference}
		volumes[1] = map[string]any{"name": "workspace", "persistentVolumeClaim": claim}
		volumes = slices.Delete(volumes, 3, 4)
	}
	if withCapabilities {
		volumes = append(volumes, map[string]any{"name": "capabilities", "emptyDir": map[string]any{}})
	}
	return volumes
}

func runnerVolumeMounts(purpose sandbox.Purpose, persistentWorkspace, withCapabilities bool) []any {
	homeMount := map[string]any{"name": "home", "mountPath": "/home/fusion"}
	if purpose == sandbox.PurposeDevelopment || purpose == sandbox.PurposeGroup {
		homeMount["subPath"] = "fusion"
	}
	workspaceMount := map[string]any{"name": "workspace", "mountPath": "/workspace"}
	if persistentWorkspace {
		workspaceMount["subPath"] = "workspace"
		homeMount["name"] = "workspace"
	}
	mounts := []any{
		map[string]any{"name": "runtime", "mountPath": "/var/lib/fusion"},
		workspaceMount,
		map[string]any{"name": "tmp", "mountPath": "/tmp"},
		homeMount,
		map[string]any{"name": "agent-session", "mountPath": "/var/run/fusion-agent"},
		map[string]any{"name": "agent-owner", "mountPath": "/var/run/fusion-owner"},
	}
	if withCapabilities {
		mounts = append(mounts, map[string]any{"name": "capabilities", "mountPath": "/var/lib/fusion/capabilities", "readOnly": true})
	}
	return mounts
}

func developmentHomeInitContainer(image string, persistentWorkspace bool) map[string]any {
	command := "umask 077\nmkdir -p /home-volume/fusion\nchmod 0700 /home-volume/fusion"
	mounts := []any{map[string]any{"name": "home", "mountPath": "/home-volume"}}
	if persistentWorkspace {
		command = "umask 077\nmkdir -p /home-volume/fusion /workspace-volume/workspace\nchmod 0700 /home-volume/fusion /workspace-volume/workspace"
		mounts[0].(map[string]any)["name"] = "workspace"
		mounts = append(mounts, map[string]any{"name": "workspace", "mountPath": "/workspace-volume"})
	}
	return map[string]any{
		"name":            "development-home-init",
		"image":           image,
		"command":         []string{"sh", "-ec", command},
		"volumeMounts":    mounts,
		"securityContext": containerSecurityObject(),
	}
}

func capabilityMaterializerContainer(task Task, secretName string) map[string]any {
	content, _ := sandbox.CapabilityLockJSON(task.CapabilityLock)
	environment := []any{
		map[string]any{"name": "FUSION_CAPABILITY_LOCK_JSON", "value": content},
		map[string]any{"name": "FUSION_CAPABILITY_ROOT", "value": "/var/lib/fusion/capabilities"},
	}
	environment = append(environment, secretEnvironment(task.CapabilityMaterializerSecretEnv, secretName)...)
	return map[string]any{
		"name":            "capability-materializer",
		"image":           task.CapabilityMaterializerImage,
		"command":         []string{"/app/fusion-capability-materializer"},
		"env":             environment,
		"volumeMounts":    []any{map[string]any{"name": "capabilities", "mountPath": "/var/lib/fusion/capabilities"}, map[string]any{"name": "tmp", "mountPath": "/tmp"}},
		"securityContext": containerSecurityObject(),
	}
}

func localMCPContainer(capability LocalMCPLock, secrets []SecretEnvVar, secretName string) map[string]any {
	container := map[string]any{
		"name":            capabilityContainerName("mcp", capability.ID),
		"image":           capability.Image,
		"ports":           []any{map[string]any{"name": "mcp", "containerPort": capability.Port}},
		"startupProbe":    httpProbe(capability.HealthPath, capability.Port, 30),
		"readinessProbe":  httpProbe(capability.HealthPath, capability.Port, 3),
		"securityContext": containerSecurityObject(),
		"volumeMounts":    []any{map[string]any{"name": "capabilities", "mountPath": "/var/lib/fusion/capabilities", "readOnly": true}, map[string]any{"name": "tmp", "mountPath": "/tmp"}},
	}
	if environment := secretEnvironment(secrets, secretName); len(environment) > 0 {
		container["env"] = environment
	}
	return container
}

func remoteMCPProxyContainer(image string, capability RemoteMCPLock, secrets []SecretEnvVar, secretName string) map[string]any {
	headers, _ := json.Marshal(capability.CredentialHeaders)
	environment := []any{
		map[string]any{"name": "FUSION_MCP_PROXY_LISTEN", "value": fmt.Sprintf("127.0.0.1:%d", capability.ProxyPort)},
		map[string]any{"name": "FUSION_MCP_PROXY_UPSTREAM", "value": capability.URL},
		map[string]any{"name": "FUSION_MCP_PROXY_HEALTH_PATH", "value": capability.HealthPath},
		map[string]any{"name": "FUSION_MCP_PROXY_CREDENTIAL_HEADERS", "value": string(headers)},
		map[string]any{"name": "FUSION_MCP_PROXY_EGRESS_URL", "value": capability.EgressProxyURL},
		map[string]any{"name": "FUSION_MCP_PROXY_EGRESS_TASK", "value": capability.EgressProxyTaskID},
		map[string]any{"name": "FUSION_MCP_PROXY_EGRESS_TOKEN_ENV", "value": capability.EgressProxyTokenEnv},
	}
	if capability.MCPGateway {
		if parsed, err := url.Parse(capability.URL); err == nil {
			environment = append(environment, map[string]any{"name": "FUSION_MCP_PROXY_GATEWAY_ORIGIN", "value": parsed.Scheme + "://" + parsed.Host})
		}
	}
	environment = append(environment, secretEnvironment(secrets, secretName)...)
	return map[string]any{
		"name":            capabilityContainerName("mcp-proxy", capability.ID),
		"image":           image,
		"command":         []string{"/app/fusion-mcp-proxy"},
		"env":             environment,
		"ports":           []any{map[string]any{"name": "mcp-proxy", "containerPort": capability.ProxyPort}},
		"startupProbe":    execProxyProbe(30),
		"readinessProbe":  execProxyProbe(3),
		"securityContext": containerSecurityObject(),
		"volumeMounts":    []any{map[string]any{"name": "tmp", "mountPath": "/tmp"}},
	}
}

func execProxyProbe(failureThreshold int) map[string]any {
	return map[string]any{
		"exec":             map[string]any{"command": []string{"/app/fusion-mcp-proxy", "healthcheck"}},
		"periodSeconds":    2,
		"failureThreshold": failureThreshold,
	}
}

func secretEnvironment(values []SecretEnvVar, secretName string) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{"name": value.Name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": value.SecretKey}}})
	}
	return result
}

func httpProbe(healthPath string, port int, failureThreshold int) map[string]any {
	return map[string]any{
		"httpGet":          map[string]any{"path": healthPath, "port": port},
		"periodSeconds":    2,
		"failureThreshold": failureThreshold,
	}
}

func capabilityContainerName(prefix, id string) string {
	normalized := strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(id)
	normalized = strings.Trim(normalized, "-")
	digest := sha256.Sum256([]byte(id))
	suffix := hex.EncodeToString(digest[:])[:8]
	maxBase := 63 - len(prefix) - len(suffix) - 2
	if len(normalized) > maxBase {
		normalized = strings.Trim(normalized[:maxBase], "-")
	}
	return prefix + "-" + normalized + "-" + suffix
}

func repositoryCloneContainer(image string, task Task, secretName string) map[string]any {
	environment := []any{
		map[string]any{"name": "FUSION_GIT_REPOSITORY_URL", "value": task.RepositoryURL},
		map[string]any{"name": "FUSION_GIT_BASE_BRANCH", "value": task.BaseBranch},
		map[string]any{"name": "FUSION_GIT_BASE_REVISION", "value": task.BaseRevision},
		map[string]any{"name": "FUSION_GIT_PROXY_ADDRESS", "value": task.GitProxyAddress},
		map[string]any{"name": "FUSION_GIT_PROXY_TASK", "value": task.GitProxyTaskID},
		map[string]any{"name": "HOME", "value": "/tmp"},
		map[string]any{"name": "GIT_TERMINAL_PROMPT", "value": "0"},
	}
	for _, value := range task.Env {
		if value.Name == "FUSION_GIT_CLONE_TIMEOUT" {
			environment = append(environment, map[string]any{"name": value.Name, "value": value.Value})
		}
	}
	for _, value := range task.InitSecretEnv {
		environment = append(environment, map[string]any{"name": value.Name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": value.SecretKey}}})
	}
	return map[string]any{
		"name":  "repository-clone",
		"image": image,
		"env":   environment,
		"command": []string{"sh", "-ec", `printf '%s\n' '#!/bin/sh' 'case "$1" in *Username*) printf "%s" "x-access-token" ;; *) printf "%s" "$FUSION_GIT_TOKEN" ;; esac' > /tmp/fusion-askpass
chmod 700 /tmp/fusion-askpass
prepare_pid=
trap 'if [ -n "$prepare_pid" ]; then kill -TERM "$prepare_pid" 2>/dev/null || true; wait "$prepare_pid" || true; fi; rm -f /tmp/fusion-askpass' EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
HTTPS_PROXY="http://$FUSION_GIT_PROXY_TASK:$FUSION_GIT_PROXY_TOKEN@$FUSION_GIT_PROXY_ADDRESS" GIT_ASKPASS=/tmp/fusion-askpass /app/fusion-harness repository-prepare --directory=/workspace/repository --url="$FUSION_GIT_REPOSITORY_URL" --branch="$FUSION_GIT_BASE_BRANCH" --revision="$FUSION_GIT_BASE_REVISION" &
prepare_pid=$!
wait "$prepare_pid"
prepare_pid=`},
		"volumeMounts": []any{
			map[string]any{"name": "workspace", "mountPath": "/workspace"},
			map[string]any{"name": "tmp", "mountPath": "/tmp"},
		},
		"securityContext": map[string]any{
			"allowPrivilegeEscalation": false,
			"readOnlyRootFilesystem":   true,
			"runAsNonRoot":             true,
			"capabilities":             map[string]any{"drop": []string{"ALL"}},
			"seccompProfile":           map[string]string{"type": "RuntimeDefault"},
		},
	}
}

func sortedStringMap(values map[string]string) map[string]string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make(map[string]string, len(values))
	for _, key := range keys {
		result[key] = values[key]
	}
	return result
}
