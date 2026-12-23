package flowschedule

import (
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// dispatchScript is the CronJob producer. It is a byte-identical copy of
// deploy/tools/automation/dispatch.py — cronjob_test.go asserts the equality —
// because go:embed cannot reach outside the package directory and the two
// renderers (the Python one operators run by hand, this one the reconciler runs)
// must ship exactly the same producer.
//
//go:embed dispatch.py
var dispatchScript embed.FS

// DispatchScript returns the embedded producer source.
func DispatchScript() string {
	body, err := dispatchScript.ReadFile("dispatch.py")
	if err != nil {
		// The file is embedded at build time; a read failure is impossible.
		panic("flow schedule producer script is missing")
	}
	return string(body)
}

// LabelTarget 把目标 ID 写在调和器创建的每个对象上，所以回收可以按标签选择对象，
// 不需要记住对象名称。标签键沿用已退役的助手例行任务的名称：集群中已有的定时编排对象
// 带这个键，换键会让调和器找不到它们。
const LabelTarget = "fusion.io/agent-cowork-routine"

// LabelName marks the objects as the shared Cowork event producer, matching what
// the Python renderer emits so a hand-rendered and a reconciled CronJob are
// indistinguishable to an operator.
const LabelName = "app.kubernetes.io/name"

// ProducerName is the LabelName value of every producer object.
const ProducerName = "cowork-event-producer"

// startingDeadlineSeconds bounds how late the CronJob controller may still start
// a missed occurrence. Beyond it the occurrence is skipped rather than fired at
// the wrong wall-clock time.
const startingDeadlineSeconds = 300

var namespacePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// RenderTarget 是一个 CronJob 的全部输入。定时编排先转换成它，再渲染、应用和回收。
type RenderTarget struct {
	// ID 是对象标签 LabelTarget 的值和对象名称，也是事件的 subject。
	ID          string
	WorkspaceID string
	// Schedule 是 5 段 Cron 表达式。
	Schedule   string
	Timezone   string
	Generation uint64
	Suspend    bool
	// IngressPath 是入口的完整路径，接在 RenderRequest.IngressBaseURL 后面。
	IngressPath string
	// Data 是每次触发都带上的固定事件数据。dispatch.py 另外写入 scheduledAt。
	Data map[string]any
}

// RenderRequest is everything a target needs to become cluster objects.
type RenderRequest struct {
	Target    RenderTarget
	Namespace string
	// IngressBaseURL is the origin the producer posts to; Target.IngressPath is
	// appended to it.
	IngressBaseURL string
	// Secret is the derived per-target ingress secret.
	Secret string
	// ProducerImage must be digest-pinned and must contain python3.
	ProducerImage string
}

// ObjectName 返回一个目标的全部对象共用的名称，即目标 ID 本身。名称不带代次：改版时原地更新
// 同名对象，所以重启后不会留下旧代次的 CronJob。
func ObjectName(targetID string) (string, error) {
	// CronJob 的名称不能超过 52 个字符，控制器还要在后面加上 Job 和 Pod 的后缀。
	if !strings.HasPrefix(targetID, FlowTargetPrefix) || len(targetID) > 52 || !namespacePattern.MatchString(targetID) {
		return "", fmt.Errorf("%w: target id does not yield a DNS label", ErrInvalid)
	}
	return targetID, nil
}

// admissibleIngressURL mirrors dispatch.py: HTTPS anywhere, plain HTTP only for
// a cluster-internal Service name, whose hostname cannot resolve outside the
// cluster network. This is the same exception the Cowork Runner endpoints take.
func admissibleIngressURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Path == "" {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return true
	case "http":
		host := parsed.Hostname()
		return strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".svc.cluster.local")
	}
	return false
}

// Render produces the Secret, ServiceAccount, Role, RoleBinding, ConfigMap and
// CronJob of one target generation, in apply order. The list is a plain
// []map[string]any so the raw REST applier needs no typed Kubernetes client.
//
// Every object shares one name and one label set. The CronJob is suspended
// rather than deleted for a disabled target, so the operator can see the
// schedule in the cluster and the applied state has a single meaning.
func Render(request RenderRequest) ([]map[string]any, error) {
	request.Namespace = strings.TrimSpace(request.Namespace)
	name, err := checkRender(request)
	if err != nil {
		return nil, err
	}
	target := request.Target
	data, err := json.Marshal(target.Data)
	if err != nil {
		return nil, ErrInvalid
	}
	labels := map[string]any{LabelName: ProducerName, LabelTarget: target.ID}
	metadata := func() map[string]any {
		// A fresh map per object: server-side apply mutates nothing here, but
		// sharing one map would make every object alias the same value.
		return map[string]any{"name": name, "namespace": request.Namespace, "labels": cloneLabels(labels)}
	}

	secret := map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": metadata(), "type": "Opaque", "stringData": map[string]any{"secret": request.Secret}}
	account := map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": metadata()}
	// The producer reads its own Job to learn the scheduled timestamp. That is
	// the whole of its cluster authority: no secrets, no other namespace.
	//
	// The verb cannot be narrowed with resourceNames: the CronJob controller
	// names each Job itself, so the name does not exist when this Role is
	// rendered. The read cannot be dropped either — the downward API projects the
	// *pod's* own fields, and the occurrence timestamp lives in an annotation the
	// CronJob controller writes onto the *Job*, which the Job controller does not
	// copy onto its pods (only the job-name and controller-uid labels are, which
	// is how JOB_NAME below is projected). So "jobs get" in this namespace, on a
	// ServiceAccount used by exactly one CronJob, is the floor.
	role := map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": metadata(),
		"rules": []any{map[string]any{"apiGroups": []any{"batch"}, "resources": []any{"jobs"}, "verbs": []any{"get"}}}}
	binding := map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": metadata(),
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": name},
		"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": name, "namespace": request.Namespace}}}
	script := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": metadata(), "data": map[string]any{"dispatch.py": DispatchScript()}}
	pod := producerPod(name, request.ProducerImage, producerEnv(name, request.IngressBaseURL, target, string(data)))
	cron := map[string]any{"apiVersion": "batch/v1", "kind": "CronJob", "metadata": metadata(), "spec": map[string]any{
		"schedule": target.Schedule, "timeZone": target.Timezone,
		"suspend": target.Suspend, "startingDeadlineSeconds": int64(startingDeadlineSeconds),
		"concurrencyPolicy": "Allow", "successfulJobsHistoryLimit": int64(1), "failedJobsHistoryLimit": int64(3),
		"jobTemplate": map[string]any{"spec": map[string]any{
			"backoffLimit": int64(3), "activeDeadlineSeconds": int64(120), "ttlSecondsAfterFinished": int64(86400),
			"template": map[string]any{"metadata": map[string]any{"labels": cloneLabels(labels)}, "spec": pod},
		}},
	}}
	return []map[string]any{secret, account, role, binding, script, cron}, nil
}

// checkRender 拒绝不能安全渲染的请求，并返回对象名称。
func checkRender(request RenderRequest) (string, error) {
	target := request.Target
	namespace := request.Namespace
	if !namespacePattern.MatchString(namespace) || len(namespace) > 63 {
		return "", fmt.Errorf("%w: invalid flow schedule namespace", ErrInvalid)
	}
	if !admissibleIngressURL(request.IngressBaseURL + target.IngressPath) {
		return "", fmt.Errorf("%w: the flow schedule ingress URL must use HTTPS, or plain HTTP on a cluster-internal *.svc host", ErrInvalid)
	}
	if !strings.Contains(request.ProducerImage, "@sha256:") {
		return "", fmt.Errorf("%w: the flow schedule producer image must be digest-pinned", ErrInvalid)
	}
	if len(request.Secret) < MinIngressSecretBytes {
		return "", fmt.Errorf("%w: the derived flow schedule ingress secret is too short", ErrInvalid)
	}
	if _, err := parseCron(target.Schedule); err != nil {
		return "", err
	}
	if _, err := time.LoadLocation(target.Timezone); err != nil {
		return "", fmt.Errorf("%w: unknown timezone %q", ErrInvalid, target.Timezone)
	}
	return ObjectName(target.ID)
}

// producerEnv 是 dispatch.py 的环境变量。
func producerEnv(name, ingressBaseURL string, target RenderTarget, data string) []any {
	return []any{
		map[string]any{"name": "SCHEDULE_ID", "value": target.ID},
		// The generation is the first half of every event id the target
		// produces, so replaying an occurrence after a schedule edit cannot
		// collide with the pre-edit occurrence.
		map[string]any{"name": "SCHEDULE_GENERATION", "value": fmt.Sprintf("%d", target.Generation)},
		map[string]any{"name": "EVENT_URL", "value": ingressBaseURL + target.IngressPath},
		map[string]any{"name": "EVENT_DATA", "value": data},
		map[string]any{"name": "EVENT_SECRET", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": name, "key": "secret"}}},
		map[string]any{"name": "POD_NAMESPACE", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.namespace"}}},
		map[string]any{"name": "JOB_NAME", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.labels['batch.kubernetes.io/job-name']"}}},
	}
}

// producerPod 是 CronJob 的 Pod 模板：一个只读、非 root、无权限提升的 dispatch 容器。
func producerPod(name, image string, env []any) map[string]any {
	return map[string]any{
		"serviceAccountName": name,
		"restartPolicy":      "Never",
		"securityContext":    map[string]any{"runAsNonRoot": true, "runAsUser": int64(10001), "seccompProfile": map[string]any{"type": "RuntimeDefault"}},
		"containers": []any{map[string]any{
			"name": "dispatch", "image": image,
			"command": []any{"python3", "/app/dispatch.py"}, "env": env,
			"securityContext": map[string]any{"readOnlyRootFilesystem": true, "allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []any{"ALL"}}},
			"resources":       map[string]any{"requests": map[string]any{"cpu": "10m", "memory": "32Mi"}, "limits": map[string]any{"cpu": "200m", "memory": "128Mi"}},
			"volumeMounts":    []any{map[string]any{"name": "script", "mountPath": "/app", "readOnly": true}},
		}},
		"volumes": []any{map[string]any{"name": "script", "configMap": map[string]any{"name": name}}},
	}
}

func cloneLabels(labels map[string]any) map[string]any {
	copied := make(map[string]any, len(labels))
	maps.Copy(copied, labels)
	return copied
}
