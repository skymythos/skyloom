package agentsandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

// UnmarshalJSON 保留 PV 来源类型，避免解码忽略 hostPath 等字段后误信混合来源。
func (v *sourcePV) UnmarshalJSON(data []byte) error {
	type plain sourcePV
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var raw struct {
		Spec map[string]json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for key := range raw.Spec {
		switch key {
		case "capacity", "accessModes", "claimRef", "persistentVolumeReclaimPolicy", "storageClassName", "mountOptions", "volumeMode", "nodeAffinity", "volumeAttributesClassName":
		default:
			decoded.SourceTypes = append(decoded.SourceTypes, key)
		}
	}
	*v = sourcePV(decoded)
	return nil
}

func (a *Adapter) localSourceVolume(ctx context.Context, claim sourceClaim, pv sourcePV, class sourceStorageClass, pod sourcePod) (*source.Volume, error) {
	if !a.localSourceSupported(pv, class) {
		return nil, fmt.Errorf("source_unsupported")
	}
	if !sourceVolumeIdentity(claim, pv, class) || !a.sourceVolumeClaim(claim, pv, class) || !a.localSourcePath(claim, pv) {
		return nil, fmt.Errorf("source_mismatch")
	}
	if !sourceVolumeFresh(claim, pv, class) || !localSourceNodeMatches(pv, pod) {
		return nil, fmt.Errorf("source_unsupported")
	}
	node, err := a.localSourceNode(ctx, pod.Spec.NodeName)
	if err != nil {
		return nil, err
	}
	if err = a.sourceClaimExclusive(ctx, claim, pod); err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(pv.Spec.Local.Path))
	local := &source.LocalVolume{Provisioner: class.Provisioner, NodeName: node.Name, NodeUID: node.UID, LocalPathDigest: hex.EncodeToString(digest[:])}
	return &source.Volume{Kind: "local", Local: local, PVName: pv.Metadata.Name, PVUID: pv.Metadata.UID, StorageClassName: class.Metadata.Name, StorageClassUID: class.Metadata.UID}, nil
}

func (a *Adapter) localSourceSupported(pv sourcePV, class sourceStorageClass) bool {
	return slices.Equal(pv.SourceTypes, []string{"local"}) && class.Provisioner == "rancher.io/local-path" &&
		slices.Contains(a.workspaceSourceLocalProvisioners, class.Provisioner) && class.VolumeBindingMode == "WaitForFirstConsumer" &&
		pv.Spec.VolumeMode == "Filesystem" && slices.Equal(pv.Spec.AccessModes, []string{"ReadWriteOnce"})
}

func (a *Adapter) localSourcePath(claim sourceClaim, pv sourcePV) bool {
	root := a.workspaceSourceLocalStorageRoot
	if !path.IsAbs(root) || path.Clean(root) != root || root == "/" || strings.ContainsAny(root, "\x00\r\n") {
		return false
	}
	if claim.Metadata.UID == "" || strings.Contains(claim.Metadata.UID, "/") {
		return false
	}
	expected := root + "/pvc-" + claim.Metadata.UID + "_" + a.namespace + "_" + claim.Metadata.Name
	return pv.Spec.Local.Path == expected && path.Clean(expected) == expected
}

func localSourceNodeMatches(pv sourcePV, pod sourcePod) bool {
	terms := pv.Spec.NodeAffinity.Required.NodeSelectorTerms
	if len(terms) != 1 || len(terms[0].MatchFields) != 0 || len(terms[0].MatchExpressions) != 1 {
		return false
	}
	expression := terms[0].MatchExpressions[0]
	return expression.Key == "kubernetes.io/hostname" && expression.Operator == "In" &&
		slices.Equal(expression.Values, []string{pod.Spec.NodeName}) && pod.Spec.NodeName != "" &&
		pv.Metadata.Annotations["local.path.provisioner/selected-node"] == pod.Spec.NodeName
}

func (a *Adapter) localSourceNode(ctx context.Context, name string) (sourceMetadata, error) {
	var node struct {
		Metadata sourceMetadata `json:"metadata"`
	}
	err := a.get(ctx, "/api/v1/nodes/"+name, &node)
	if err != nil {
		return node.Metadata, err
	}
	metadata := node.Metadata
	if metadata.Name != name || metadata.UID == "" || metadata.DeletionTimestamp != nil || metadata.Labels["kubernetes.io/hostname"] != name {
		return metadata, fmt.Errorf("source_mismatch")
	}
	return metadata, nil
}

// sourceClaimExclusive 检查整个 namespace；标签选择器无法发现非本 Sandbox 的消费者。
// 集群控制面、节点及 provisioner 管理员属于信任根，不能抵御管理员并发改写挂载。
func (a *Adapter) sourceClaimExclusive(ctx context.Context, claim sourceClaim, selected sourcePod) error {
	var list struct {
		Items []sourcePod `json:"items"`
	}
	if err := a.get(ctx, a.coreResourcePath("pods"), &list); err != nil {
		return err
	}
	found := false
	for _, pod := range list.Items {
		if !sourcePodUsesClaim(pod, claim.Metadata.Name) {
			continue
		}
		if pod.Metadata.UID != selected.Metadata.UID || pod.Metadata.Name != selected.Metadata.Name {
			return fmt.Errorf("source_mismatch")
		}
		found = true
	}
	if !found {
		return fmt.Errorf("source_mismatch")
	}
	return nil
}

func sourcePodUsesClaim(pod sourcePod, name string) bool {
	for _, volume := range pod.Spec.Volumes {
		claim, _ := volume["persistentVolumeClaim"].(map[string]any)
		if claim["claimName"] == name {
			return true
		}
	}
	return false
}
