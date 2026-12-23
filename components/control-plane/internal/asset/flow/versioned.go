package flowregistry

import (
	"fmt"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
)

func versionEngine(now func() time.Time) versioned.Engine[Spec] {
	return versioned.Engine[Spec]{Clone: cloneSpec, Digest: specDigest, Now: now}
}

func versionState(definition *Definition) versioned.State[Spec] {
	if definition == nil {
		return versioned.State[Spec]{}
	}
	return versioned.State[Spec]{Draft: definition.Draft, Releases: definition.Releases, Tags: definition.Tags, TagRevision: definition.TagRevision}
}

func applyVersionState(definition *Definition, state versioned.State[Spec]) {
	definition.Draft = state.Draft
	definition.Releases = state.Releases
	definition.Tags = state.Tags
	definition.TagRevision = state.TagRevision
}

func versionError(violation versioned.Violation) error {
	switch violation {
	case versioned.ViolationInvalid:
		return ErrInvalid
	case versioned.ViolationNotFound:
		return ErrNotFound
	case versioned.ViolationRevisionConflict:
		return ErrRevisionConflict
	case versioned.ViolationVersionExists:
		return ErrVersionExists
	default:
		return fmt.Errorf("unknown flow version violation %d", violation)
	}
}
