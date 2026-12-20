package agentsandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func decodeSourceRecord(metadata objectMetadata) (source.Record, error) {
	var record source.Record
	value := metadata.Annotations[source.AnnotationKey]
	if len(value) == 0 || len(value) > 65536 {
		return record, errors.New("workspace source record missing or oversized")
	}
	decoder := json.NewDecoder(bytes.NewBufferString(value))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return record, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return record, errors.New("workspace source trailing data")
	}
	if record.SchemaVersion != source.SchemaVersion || !validSourceNonce(record.Binding.Nonce) {
		return record, errors.New("workspace source schema or nonce mismatch")
	}
	switch record.Phase {
	case "candidate", "sandbox_reserved", "sandbox_bound", "consumer_bound":
	default:
		return record, errors.New("workspace source phase mismatch")
	}
	return record, nil
}

func validSourceNonce(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

func (a *Adapter) candidateRecord(workspace sandbox.PersistentWorkspace) (*source.Record, error) {
	if workspace.BootstrapOwnerID == "" || workspace.BootstrapEnvironmentID == "" {
		return nil, nil
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	return &source.Record{SchemaVersion: source.SchemaVersion, Phase: "candidate", Binding: source.Binding{
		Nonce: hex.EncodeToString(nonce[:]), InstallationID: a.installationID, ProviderInstanceID: a.providerInstanceID,
		OwnerID: workspace.BootstrapOwnerID, EnvironmentID: workspace.BootstrapEnvironmentID, PVCName: workspace.Reference,
	}}, nil
}

func (a *Adapter) sourceOwned(metadata objectMetadata, record source.Record) bool {
	binding := record.Binding
	return metadata.Name == binding.PVCName && metadata.UID != "" && metadata.ResourceVersion != "" &&
		a.sourceMetadataOwned(metadata) &&
		binding.InstallationID == a.installationID && binding.ProviderInstanceID == a.providerInstanceID && binding.OwnerID != "" && binding.EnvironmentID != "" &&
		(binding.PVCUID == "" || binding.PVCUID == metadata.UID)
}

func (a *Adapter) sourceMetadataOwned(metadata objectMetadata) bool {
	return metadata.Labels[managedByLabel] == "fusion" && metadata.Labels[installationIDLabel] == a.installationID
}

func (a *Adapter) sourceCAS(ctx context.Context, metadata objectMetadata, record source.Record) error {
	value, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if metadata.UID == "" || metadata.ResourceVersion == "" {
		return fmt.Errorf("workspace source CAS requires identity")
	}
	patch := map[string]any{"metadata": map[string]any{"uid": metadata.UID, "resourceVersion": metadata.ResourceVersion, "annotations": map[string]string{source.AnnotationKey: string(value)}}}
	return a.rawPatch(ctx, a.coreResourcePath("persistentvolumeclaims", metadata.Name), patch)
}

func (a *Adapter) workspaceBootstrap(ctx context.Context, metadata objectMetadata) *sandbox.WorkspaceBootstrapRef {
	record, err := decodeSourceRecord(metadata)
	if err != nil || !a.sourceOwned(metadata, record) {
		return nil
	}
	if record.Binding.PVCUID == "" {
		if record.Phase != "candidate" {
			return nil
		}
		record, err = a.mutateSourceRecord(ctx, metadata.Name, func(_ sourceClaim, current source.Record) (source.Record, error) {
			if current.Binding.PVCUID == "" && current.Phase != "candidate" {
				return current, errors.New("workspace source candidate changed")
			}
			current.Binding.PVCUID = metadata.UID
			return current, nil
		})
		if err != nil {
			return nil
		}
	}
	binding := record.Binding
	return &sandbox.WorkspaceBootstrapRef{Nonce: binding.Nonce, OwnerID: binding.OwnerID, EnvironmentID: binding.EnvironmentID, Identity: binding.PVCUID}
}

func (a *Adapter) mutateSourceRecord(ctx context.Context, name string, change func(sourceClaim, source.Record) (source.Record, error)) (source.Record, error) {
	for range 3 {
		claim, current, err := a.readWorkspaceSource(ctx, name)
		if err != nil {
			return current, err
		}
		desired, err := change(claim, current)
		if err != nil {
			return current, err
		}
		if reflect.DeepEqual(current, desired) {
			return current, nil
		}
		err = a.sourceCAS(ctx, claim.Metadata.objectMetadata, desired)
		if err == nil {
			return desired, nil
		}
		if isConflict(err) {
			continue
		}
		_, observed, readErr := a.readWorkspaceSource(ctx, name)
		if readErr == nil && reflect.DeepEqual(observed, desired) {
			return observed, nil
		}
		return current, err
	}
	return source.Record{}, errors.New("workspace source CAS conflicted")
}
