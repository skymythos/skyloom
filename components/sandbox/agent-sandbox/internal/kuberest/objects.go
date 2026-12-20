package kuberest

import (
	"errors"
	"maps"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	ManagedByLabel                    = "app.kubernetes.io/managed-by"
	TaskIDLabel                       = "fusion.io/task-id"
	InstallationIDLabel               = "fusion.io/installation-id"
	DefaultPersistentWorkspaceStorage = "50Gi"
)

type Condition struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type ObjectMetadata struct {
	DeletionTimestamp *time.Time        `json:"deletionTimestamp,omitempty"`
	Name              string            `json:"name"`
	UID               string            `json:"uid"`
	ResourceVersion   string            `json:"resourceVersion"`
	Labels            map[string]string `json:"labels"`
	Annotations       map[string]string `json:"annotations"`
	OwnerReferences   []OwnerReference  `json:"ownerReferences"`
}

type OwnerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller bool   `json:"controller"`
}

type PodRead struct {
	Metadata ObjectMetadata `json:"metadata"`
	Status   struct {
		PodIP      string      `json:"podIP"`
		Conditions []Condition `json:"conditions"`
		Phase      string      `json:"phase"`
	} `json:"status"`
}

type PodList struct {
	Items []PodRead `json:"items"`
}

func (list PodList) TerminalControllerPod(sandboxUID, installationID, taskID string) (*PodRead, error) {
	var terminal *PodRead
	for _, pod := range list.Items {
		if !isTerminalControllerPod(pod, sandboxUID, installationID, taskID) {
			continue
		}
		if terminal != nil {
			return nil, errors.New("refusing to delete ambiguous terminal Development Environment Pods")
		}
		candidate := pod
		terminal = &candidate
	}
	return terminal, nil
}

func isTerminalControllerPod(pod PodRead, sandboxUID, installationID, taskID string) bool {
	if pod.Metadata.Labels[ManagedByLabel] != "fusion" || pod.Metadata.Labels[InstallationIDLabel] != installationID || pod.Metadata.Labels[TaskIDLabel] != taskID {
		return false
	}
	if !TerminalPodPhase(pod.Status.Phase) || pod.Metadata.Name == "" || pod.Metadata.UID == "" || pod.Metadata.ResourceVersion == "" {
		return false
	}
	return hasControllerOwner(pod.Metadata.OwnerReferences, sandboxUID)
}

func hasControllerOwner(owners []OwnerReference, sandboxUID string) bool {
	for _, owner := range owners {
		if owner.Controller && owner.UID == sandboxUID {
			return true
		}
	}
	return false
}

type SandboxStatus struct {
	PodIPs     []string    `json:"podIPs"`
	Conditions []Condition `json:"conditions"`
	NodeName   string      `json:"nodeName,omitempty"`
}

type SandboxRead struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     struct {
		OperatingMode string `json:"operatingMode"`
		PodTemplate   struct {
			Spec struct {
				Containers     []map[string]any `json:"containers"`
				InitContainers []map[string]any `json:"initContainers"`
				Volumes        []map[string]any `json:"volumes"`
			} `json:"spec"`
		} `json:"podTemplate"`
	} `json:"spec"`
	Status SandboxStatus `json:"status"`
}

type SandboxList struct {
	Items []SandboxRead `json:"items"`
}

type ServiceRead struct {
	Spec struct {
		Ports []struct {
			Name     string `json:"name"`
			Port     int32  `json:"port"`
			NodePort int32  `json:"nodePort"`
		} `json:"ports"`
	} `json:"spec"`
}

type PersistentVolumeClaimRead struct {
	Metadata ObjectMetadata `json:"metadata"`
	Spec     struct {
		StorageClassName string `json:"storageClassName"`
		Resources        struct {
			Requests map[string]string `json:"requests"`
		} `json:"resources"`
	} `json:"spec"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

func StorageRequestGiB(value string) (int, error) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasSuffix(trimmed, "Gi") {
		return 0, errors.New("must be a whole GiB quantity")
	}
	sizeGiB, err := strconv.Atoi(strings.TrimSuffix(trimmed, "Gi"))
	if err != nil || sizeGiB <= 0 {
		return 0, errors.New("must be a positive whole GiB quantity")
	}
	return sizeGiB, nil
}

func Ready(conditions []Condition) bool {
	for _, condition := range conditions {
		if condition.Type == "Ready" {
			return condition.Status == "True"
		}
	}
	return false
}

func Phase(conditions []Condition) sandbox.Phase {
	for _, condition := range conditions {
		if condition.Type == "Finished" && condition.Status == "True" {
			if condition.Reason == "PodSucceeded" {
				return sandbox.PhaseSucceeded
			}
			return sandbox.PhaseFailed
		}
	}
	if Ready(conditions) {
		return sandbox.PhaseRunning
	}
	return sandbox.PhasePending
}

func TerminalPhase(value sandbox.Phase) bool {
	return value == sandbox.PhaseSucceeded || value == sandbox.PhaseFailed
}

func TerminalPodPhase(value string) bool {
	return strings.EqualFold(value, "Succeeded") || strings.EqualFold(value, "Failed")
}

func ControllerOwnsPod(pod PodRead, sandboxUID string) bool {
	for _, owner := range pod.Metadata.OwnerReferences {
		if owner.Controller && owner.UID == sandboxUID {
			return true
		}
	}
	return false
}

func FirstRoutableIP(values []string) string {
	for _, value := range values {
		ip := net.ParseIP(strings.TrimSpace(value))
		if ip != nil && ip.IsGlobalUnicast() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			return ip.String()
		}
	}
	return ""
}

func DirectRunnerAccess(endpoint, webEndpoint string) sandbox.RunnerAccess {
	if strings.TrimSpace(endpoint) == "" {
		return sandbox.RunnerAccess{}
	}
	return sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: endpoint, WebEndpoint: webEndpoint, Generation: 1}
}

func AccessServiceObject(name string, labels map[string]string, accessPorts []sandbox.AccessPort) map[string]any {
	ports := make([]any, 0, len(accessPorts))
	serviceType := "ClusterIP"
	for _, access := range accessPorts {
		ports = append(ports, map[string]any{"name": access.Name, "port": access.Port, "targetPort": access.Name})
		if access.Exposure == sandbox.AccessNode {
			serviceType = "NodePort"
		}
	}
	return map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": name, "labels": labels}, "spec": map[string]any{"type": serviceType, "selector": map[string]string{TaskIDLabel: labels[TaskIDLabel], InstallationIDLabel: labels[InstallationIDLabel]}, "ports": ports}}
}

func PersistentVolumeClaimObject(name string, labels map[string]string, storageClassName string) map[string]any {
	metadataLabels := make(map[string]string, len(labels))
	maps.Copy(metadataLabels, labels)
	spec := map[string]any{
		"accessModes": []string{"ReadWriteOnce"},
		"resources":   map[string]any{"requests": map[string]string{"storage": DefaultPersistentWorkspaceStorage}},
	}
	if storageClassName != "" {
		spec["storageClassName"] = storageClassName
	}
	return map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": name, "labels": metadataLabels}, "spec": spec}
}
