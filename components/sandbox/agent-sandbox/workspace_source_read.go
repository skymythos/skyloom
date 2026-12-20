package agentsandbox

import (
	"encoding/json"
	"time"
)

type sourceMetadata struct {
	objectMetadata
	CreationTimestamp time.Time `json:"creationTimestamp"`
	Namespace         string    `json:"namespace"`
}

type sourceClaim struct {
	Metadata sourceMetadata `json:"metadata"`
	Spec     struct {
		VolumeName       string          `json:"volumeName"`
		StorageClassName string          `json:"storageClassName"`
		DataSource       json.RawMessage `json:"dataSource"`
		DataSourceRef    json.RawMessage `json:"dataSourceRef"`
		Selector         json.RawMessage `json:"selector"`
		VolumeMode       string          `json:"volumeMode"`
		AccessModes      []string        `json:"accessModes"`
	} `json:"spec"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

type sourcePV struct {
	SourceTypes []string       `json:"-"`
	Metadata    sourceMetadata `json:"metadata"`
	Spec        struct {
		Local *struct {
			Path string `json:"path"`
		} `json:"local"`
		NodeAffinity struct {
			Required struct {
				NodeSelectorTerms []struct {
					MatchExpressions []struct {
						Key      string   `json:"key"`
						Operator string   `json:"operator"`
						Values   []string `json:"values"`
					} `json:"matchExpressions"`
					MatchFields []json.RawMessage `json:"matchFields"`
				} `json:"nodeSelectorTerms"`
			} `json:"required"`
		} `json:"nodeAffinity"`
		VolumeMode  string   `json:"volumeMode"`
		AccessModes []string `json:"accessModes"`
		CSI         struct {
			Driver           string            `json:"driver"`
			VolumeHandle     string            `json:"volumeHandle"`
			FSType           string            `json:"fsType"`
			VolumeAttributes map[string]string `json:"volumeAttributes"`
		} `json:"csi"`
		ClaimRef struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
			UID       string `json:"uid"`
		} `json:"claimRef"`
		StorageClassName              string `json:"storageClassName"`
		PersistentVolumeReclaimPolicy string `json:"persistentVolumeReclaimPolicy"`
	} `json:"spec"`
}

type sourceStorageClass struct {
	Metadata          sourceMetadata    `json:"metadata"`
	Provisioner       string            `json:"provisioner"`
	VolumeBindingMode string            `json:"volumeBindingMode"`
	Parameters        map[string]string `json:"parameters"`
	ReclaimPolicy     string            `json:"reclaimPolicy"`
}

type sourcePod struct {
	Metadata sourceMetadata `json:"metadata"`
	Spec     struct {
		EphemeralContainers          []map[string]any `json:"ephemeralContainers"`
		NodeName                     string           `json:"nodeName"`
		HostPID                      bool             `json:"hostPID"`
		HostIPC                      bool             `json:"hostIPC"`
		HostNetwork                  bool             `json:"hostNetwork"`
		ShareProcessNamespace        bool             `json:"shareProcessNamespace"`
		RestartPolicy                string           `json:"restartPolicy"`
		AutomountServiceAccountToken *bool            `json:"automountServiceAccountToken"`
		Containers                   []map[string]any `json:"containers"`
		InitContainers               []map[string]any `json:"initContainers"`
		Volumes                      []map[string]any `json:"volumes"`
	} `json:"spec"`
	Status struct {
		ContainerStatuses     []sourceContainerStatus `json:"containerStatuses"`
		InitContainerStatuses []sourceContainerStatus `json:"initContainerStatuses"`
	} `json:"status"`
}

type sourceContainerStatus struct {
	Name         string `json:"name"`
	RestartCount int    `json:"restartCount"`
	State        struct {
		Running    json.RawMessage `json:"running"`
		Terminated json.RawMessage `json:"terminated"`
		Waiting    json.RawMessage `json:"waiting"`
	} `json:"state"`
}

func sourceClaimUnrestored(claim sourceClaim) bool {
	return len(claim.Spec.DataSource) == 0 && len(claim.Spec.DataSourceRef) == 0 && len(claim.Spec.Selector) == 0 && claim.Metadata.DeletionTimestamp == nil
}
