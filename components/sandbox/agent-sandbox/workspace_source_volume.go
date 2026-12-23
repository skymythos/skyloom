package agentsandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func (a *Adapter) workspaceSourceVolume(ctx context.Context, claim sourceClaim, pod sourcePod) (*source.Volume, error) {
	if !sourceClaimFilesystem(claim) {
		return nil, fmt.Errorf("source_unsupported")
	}
	if claim.Status.Phase != "Bound" || claim.Spec.VolumeName == "" {
		return nil, nil
	}
	var volume sourcePV
	if err := a.get(ctx, "/api/v1/persistentvolumes/"+claim.Spec.VolumeName, &volume); err != nil {
		return nil, err
	}
	var class sourceStorageClass
	if claim.Spec.StorageClassName == "" {
		return nil, fmt.Errorf("source_unsupported")
	}
	if err := a.get(ctx, "/apis/storage.k8s.io/v1/storageclasses/"+claim.Spec.StorageClassName, &class); err != nil {
		return nil, err
	}
	if volume.Spec.Local != nil {
		return a.localSourceVolume(ctx, claim, volume, class, pod)
	}
	if err := a.validateSourceVolume(claim, volume, class); err != nil {
		return nil, err
	}
	// Retain NAS 的目录隔离还须核对所有 Pod，不能由 Sandbox 标签推断独占。
	if !sourceVolumeFresh(claim, volume, class) {
		if err := a.sourceClaimExclusive(ctx, claim, pod); err != nil {
			return nil, err
		}
	}
	digest := sha256.Sum256([]byte(volume.Spec.CSI.VolumeHandle))
	return &source.Volume{PVName: volume.Metadata.Name, PVUID: volume.Metadata.UID, StorageClassName: class.Metadata.Name, StorageClassUID: class.Metadata.UID, CSIDriver: volume.Spec.CSI.Driver, VolumeHandleDigest: hex.EncodeToString(digest[:])}, nil
}

func (a *Adapter) validateSourceVolume(claim sourceClaim, volume sourcePV, class sourceStorageClass) error {
	if !a.sourceDriverSupported(volume, class) {
		return fmt.Errorf("source_unsupported")
	}
	if !sourceVolumeIdentity(claim, volume, class) || !a.sourceVolumeClaim(claim, volume, class) {
		return fmt.Errorf("source_mismatch")
	}
	if !sourceVolumeFresh(claim, volume, class) && !sourceNASRetainFresh(claim, volume, class) {
		return fmt.Errorf("source_unsupported")
	}
	return nil
}

func (a *Adapter) sourceDriverSupported(volume sourcePV, class sourceStorageClass) bool {
	return slices.Equal(volume.SourceTypes, []string{"csi"}) && slices.Contains(a.workspaceSourceCSIDrivers, class.Provisioner) && class.Provisioner != "" && volume.Spec.CSI.Driver == class.Provisioner && volume.Spec.CSI.VolumeHandle != "" && (class.VolumeBindingMode == "Immediate" || class.VolumeBindingMode == "WaitForFirstConsumer")
}

func sourceVolumeIdentity(claim sourceClaim, volume sourcePV, class sourceStorageClass) bool {
	return volume.Metadata.Name == claim.Spec.VolumeName && volume.Metadata.UID != "" && volume.Metadata.DeletionTimestamp == nil && class.Metadata.DeletionTimestamp == nil && class.Metadata.UID != "" && class.Metadata.Name == claim.Spec.StorageClassName
}

func (a *Adapter) sourceVolumeClaim(claim sourceClaim, volume sourcePV, class sourceStorageClass) bool {
	ref := volume.Spec.ClaimRef
	return ref.Name == claim.Metadata.Name && ref.UID == claim.Metadata.UID && ref.Namespace == a.namespace && volume.Spec.StorageClassName == class.Metadata.Name
}

func sourceVolumeFresh(claim sourceClaim, volume sourcePV, class sourceStorageClass) bool {
	return volume.Spec.PersistentVolumeReclaimPolicy == "Delete" && sourceVolumeProvisionedFresh(claim, volume, class)
}

func sourceVolumeProvisionedFresh(claim sourceClaim, volume sourcePV, class sourceStorageClass) bool {
	return volume.Metadata.Annotations["pv.kubernetes.io/provisioned-by"] == class.Provisioner && !claim.Metadata.CreationTimestamp.IsZero() && !volume.Metadata.CreationTimestamp.IsZero() && !volume.Metadata.CreationTimestamp.Before(claim.Metadata.CreationTimestamp)
}

func sourceClaimFilesystem(claim sourceClaim) bool {
	return sourceClaimUnrestored(claim) && claim.Spec.VolumeMode == "Filesystem" && slices.Equal(claim.Spec.AccessModes, []string{"ReadWriteOnce"})
}
