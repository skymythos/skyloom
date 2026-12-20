package toolchain

import runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"

// ToRunnerLock projects the catalog-owned lock onto the runtime contract.
// Governance records remain in the control plane; only immutable execution
// input crosses into Sandbox and Runner components.
func (lock Lock) ToRunnerLock() runnerv1.ToolchainLock {
	result := runnerv1.ToolchainLock{
		SchemaVersion:      lock.SchemaVersion,
		RepositoryRevision: lock.RepositoryRevision,
		PolicyRevision:     lock.PolicyRevision,
		Platform:           lock.Platform,
		Inputs:             make([]runnerv1.ToolchainInput, len(lock.Inputs)),
		Components:         make([]runnerv1.ToolchainComponent, len(lock.Components)),
		SourceProfile: runnerv1.FrozenSourceProfile{
			ID:             lock.SourceProfile.ID,
			Revision:       lock.SourceProfile.Revision,
			Endpoints:      make(map[runnerv1.ToolchainKind]string, len(lock.SourceProfile.Endpoints)),
			PublicFallback: lock.SourceProfile.PublicFallback,
			CredentialRef:  lock.SourceProfile.CredentialRef,
			CARef:          lock.SourceProfile.CARef,
		},
	}
	for index, input := range lock.Inputs {
		result.Inputs[index] = runnerv1.ToolchainInput{Path: input.Path, SHA256: input.SHA256}
	}
	for index, component := range lock.Components {
		result.Components[index] = runnerv1.ToolchainComponent{
			Kind:              runnerv1.ToolchainKind(component.Kind),
			ReleaseID:         component.ReleaseID,
			Version:           component.Version,
			Platform:          component.Platform,
			RunnerImageDigest: component.RunnerImageDigest,
			Activation:        cloneMap(component.Activation),
		}
	}
	for kind, endpoint := range lock.SourceProfile.Endpoints {
		result.SourceProfile.Endpoints[runnerv1.ToolchainKind(kind)] = endpoint
	}
	return result
}

// FromRunnerLock restores the catalog value used by control-plane persistence
// and policy code without making runtime consumers import this package.
func FromRunnerLock(lock runnerv1.ToolchainLock) Lock {
	result := Lock{
		SchemaVersion:      lock.SchemaVersion,
		RepositoryRevision: lock.RepositoryRevision,
		PolicyRevision:     lock.PolicyRevision,
		Platform:           lock.Platform,
		Inputs:             make([]Input, len(lock.Inputs)),
		Components:         make([]Component, len(lock.Components)),
		SourceProfile: FrozenSourceProfile{
			ID:             lock.SourceProfile.ID,
			Revision:       lock.SourceProfile.Revision,
			Endpoints:      make(map[Kind]string, len(lock.SourceProfile.Endpoints)),
			PublicFallback: lock.SourceProfile.PublicFallback,
			CredentialRef:  lock.SourceProfile.CredentialRef,
			CARef:          lock.SourceProfile.CARef,
		},
	}
	for index, input := range lock.Inputs {
		result.Inputs[index] = Input{Path: input.Path, SHA256: input.SHA256}
	}
	for index, component := range lock.Components {
		result.Components[index] = Component{
			Kind:              Kind(component.Kind),
			ReleaseID:         component.ReleaseID,
			Version:           component.Version,
			Platform:          component.Platform,
			RunnerImageDigest: component.RunnerImageDigest,
			Activation:        cloneMap(component.Activation),
		}
	}
	for kind, endpoint := range lock.SourceProfile.Endpoints {
		result.SourceProfile.Endpoints[Kind(kind)] = endpoint
	}
	return result
}
