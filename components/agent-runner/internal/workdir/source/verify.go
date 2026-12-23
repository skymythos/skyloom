// Package source 验证 provider 和独立 init 共同建立的首次卷/Pod 来源。
package source

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

var ErrUnproven = errors.New("workspace source unproven")

// Verified 的字段不对组合根开放，原始JSON/env不能直接构造可用证明。
type Verified struct{ identity, rootIdentity string }

func (v *Verified) Identity() string {
	if v == nil {
		return ""
	}
	return v.identity
}

func rootIdentity(name string) (string, error) {
	info, err := os.Stat(name)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return "", ErrUnproven
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}

func (v *Verified) ValidForRoot(root string) bool {
	if v == nil || v.identity == "" {
		return false
	}
	identity, err := rootIdentity(root)
	return err == nil && identity == v.rootIdentity
}

type verifyPaths struct{ provider, marker, process, root string }
type expectedIdentity struct {
	owner, environment, nonce, pod string
	generation                     uint64
	kind                           string
}

func verifyAndConsume(paths verifyPaths, expected expectedIdentity, kernel func(string, string) error) (*Verified, error) {
	if err := kernel(paths.provider, paths.marker); err != nil {
		return nil, errors.Join(ErrUnproven, err)
	}
	raw, err := verifyDocuments(paths, expected)
	if err != nil {
		return nil, err
	}

	identity, err := rootIdentity(paths.root)
	if err != nil {
		return nil, errors.Join(ErrUnproven, err)
	}
	consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: expected.nonce, PodUID: expected.pod}
	if err = writeExclusiveDocument(paths.process, consumption); err != nil {
		return nil, errors.Join(ErrUnproven, err)
	}
	return &Verified{identity: digest(raw), rootIdentity: identity}, nil
}

func validReadySource(result sourcev1.Result, expected expectedIdentity) bool {
	b := result.Binding
	if result.SchemaVersion != sourcev1.SchemaVersion || result.Status != "ready" || result.Reason != "" {
		return false
	}
	if !bindingMatches(result.Binding, expected) {
		return false
	}
	if !validNonce(b.Nonce) || !validRunnerImage(b.RunnerImage) {
		return false
	}
	if !allNonempty(b.InstallationID, b.ProviderInstanceID, b.SandboxName, b.SandboxUID, b.SpecDigest, b.PodUID, b.OwnerID, b.EnvironmentID) {
		return false
	}
	return validSourceVolume(result)
}

func validSourceVolume(result sourcev1.Result) bool {
	b := result.Binding
	if b.SourceKind == sourcev1.EphemeralWorkflow {
		return result.Volume == nil && b.PVCName == "" && b.PVCUID == ""
	}
	if b.SourceKind != "" || result.Volume == nil || !allNonempty(b.PVCName, b.PVCUID) {
		return false
	}
	return result.Volume.Valid()
}

func allNonempty(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}
func validNonce(value string) bool {
	if len(value) != 64 {
		return false
	}
	return strings.Trim(value, "0123456789abcdef") == ""
}

func validRunnerImage(value string) bool {
	name, sha, found := strings.Cut(value, "@sha256:")
	return found && name != "" && !strings.ContainsAny(name, " \t\r\n,@") && validNonce(sha)
}

func verifyDocuments(paths verifyPaths, expected expectedIdentity) ([]byte, error) {
	var marker sourcev1.Marker
	if _, err := readDocument(paths.marker, &marker); err != nil {
		return nil, errors.Join(ErrUnproven, err)
	}
	if !markerMatches(marker, expected) {
		return nil, ErrUnproven
	}
	var result sourcev1.Result
	raw, err := readDocument(paths.provider, &result)
	if err != nil {
		return nil, errors.Join(ErrUnproven, err)
	}
	if digest(raw) != marker.ProviderDigest || !validReadySource(result, expected) {
		return nil, ErrUnproven
	}
	return raw, nil
}

func markerMatches(marker sourcev1.Marker, expected expectedIdentity) bool {
	return marker.SchemaVersion == sourcev1.SchemaVersion && marker.Status == "ready" && marker.Reason == "" && marker.Nonce == expected.nonce && marker.PodUID == expected.pod
}

func bindingMatches(binding sourcev1.Binding, expected expectedIdentity) bool {
	return binding.SourceKind == expected.kind && binding.Nonce == expected.nonce && binding.PodUID == expected.pod && binding.OwnerID == expected.owner && binding.EnvironmentID == expected.environment && binding.ConsumerGeneration == expected.generation && validSourceGeneration(binding.SourceKind, expected.generation)
}

func validSourceGeneration(kind string, generation uint64) bool {
	if kind == sourcev1.EphemeralWorkflow {
		return generation > 0
	}
	return generation == 1
}
